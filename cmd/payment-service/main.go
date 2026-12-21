package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/signal"
	"strings"
	"syscall"

	auditpublisher "grpc-bank/internal/audit/publisher"
	auditservice "grpc-bank/internal/audit/service"
	"grpc-bank/internal/payment/config"
	"grpc-bank/internal/payment/handler"
	"grpc-bank/internal/payment/integration"
	"grpc-bank/internal/payment/repository"
	"grpc-bank/internal/payment/service"
	accountpb "grpc-bank/pkg/api/account"
	auditpb "grpc-bank/pkg/api/audit"
	paymentpb "grpc-bank/pkg/api/payment"
	"grpc-bank/pkg/env"
	"grpc-bank/pkg/logging"
	"grpc-bank/pkg/postgres"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/reflection"
)

func splitCSV(s string) []string {
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func main() {
	logger := logging.New("payment-service")
	ctx := context.Background()

	if err := env.Load(env.File()); err != nil {
		logger.Fatal(ctx, "env load error", err)
	}
	cfg, err := config.Load()
	if err != nil {
		logger.Fatal(ctx, "config load error", err)
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	dbPool, err := postgres.NewPGXPool(ctx, cfg.DBURL)
	if err != nil {
		logger.Fatal(ctx, "db connection error", err)
	}
	defer dbPool.Close()
	logger.Info(ctx, "postgres pool ready", logging.Field{Key: "database", Value: "payments_db"})

	accountConn, err := grpc.NewClient(
		cfg.AccountServiceAddr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithUnaryInterceptor(logging.UnaryClientInterceptor()),
	)
	if err != nil {
		logger.Fatal(ctx, "account service client connection error", err)
	}
	defer func() {
		if err := accountConn.Close(); err != nil {
			logger.Warn(ctx, "error closing account service connection", err)
		}
	}()
	accountClient := accountpb.NewAccountServiceClient(accountConn)

	auditConn, err := grpc.NewClient(
		cfg.AuditServiceAddr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithUnaryInterceptor(logging.UnaryClientInterceptor()),
	)
	if err != nil {
		logger.Fatal(ctx, "audit service client connection error", err)
	}
	defer func() {
		if err := auditConn.Close(); err != nil {
			logger.Warn(ctx, "error closing audit service connection", err)
		}
	}()
	auditClient := auditpb.NewAuditServiceClient(auditConn)

	brokers := splitCSV(cfg.KafkaBrokers)
	transferPublisher := service.NewKafkaPublisher(brokers, cfg.KafkaTransferTopic)
	defer func() { _ = transferPublisher.Close() }()

	dlqWriter := integration.NewDLQWriter(brokers, cfg.KafkaDLQTopic)
	defer func() { _ = dlqWriter.Close() }()
	integrationProcessor := integration.NewProcessor(
		integration.MockAdapter{},
		repository.NewProcessedEventRepository(dbPool),
		dlqWriter,
		cfg.KafkaDLQTopic,
	)
	go func() {
		reader := integration.NewReader(brokers, cfg.KafkaTransferTopic, cfg.KafkaConsumerGroup)
		if err := integration.Run(ctx, reader, integrationProcessor); err != nil && ctx.Err() == nil {
			logger.Error(ctx, "integration consumer stopped", err)
		}
	}()

	paymentService := service.NewPaymentServiceWithDeps(
		repository.NewPaymentRepository(dbPool),
		accountClient,
		transferPublisher,
		auditservice.NewAsyncPublisher(auditpublisher.NewGRPCPublisher(auditClient)),
	)
	paymentHandler := handler.NewPaymentHandler(paymentService)

	lis, err := net.Listen("tcp", fmt.Sprintf(":%s", cfg.GRPCPort))
	if err != nil {
		logger.Fatal(ctx, "tcp port open error", err, logging.Field{Key: "port", Value: cfg.GRPCPort})
	}

	grpcServer := grpc.NewServer(grpc.UnaryInterceptor(logging.UnaryServerInterceptor(logger)))
	paymentpb.RegisterPaymentServiceServer(grpcServer, paymentHandler)
	reflection.Register(grpcServer)

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sigChan
		logger.Info(ctx, "termination signal received")
		grpcServer.GracefulStop()
		cancel()
	}()

	logger.Info(ctx, "payment service started", logging.Field{Key: "grpc_port", Value: cfg.GRPCPort})
	if err := grpcServer.Serve(lis); err != nil && err != grpc.ErrServerStopped {
		logger.Fatal(ctx, "gRPC server crashed", err)
	}
	logger.Info(ctx, "payment service stopped")
}
