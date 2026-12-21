package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/signal"
	"syscall"

	"grpc-bank/internal/audit/config"
	"grpc-bank/internal/audit/handler"
	"grpc-bank/internal/audit/repository"
	"grpc-bank/internal/audit/service"
	auditpb "grpc-bank/pkg/api/audit"
	"grpc-bank/pkg/env"
	"grpc-bank/pkg/logging"
	"grpc-bank/pkg/postgres"

	"google.golang.org/grpc"
	"google.golang.org/grpc/reflection"
)

func main() {
	logger := logging.New("audit-service")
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

	pool, err := postgres.NewPGXPool(ctx, cfg.DBURL)
	if err != nil {
		logger.Fatal(ctx, "postgres connect error", err)
	}
	defer pool.Close()

	svc := service.NewAuditService(repository.NewAuditRepository(pool))
	h := handler.NewAuditHandler(svc)

	grpcServer := grpc.NewServer(grpc.UnaryInterceptor(logging.UnaryServerInterceptor(logger)))
	auditpb.RegisterAuditServiceServer(grpcServer, h)
	reflection.Register(grpcServer)

	lis, err := net.Listen("tcp", fmt.Sprintf(":%s", cfg.GRPCPort))
	if err != nil {
		logger.Fatal(ctx, "failed to listen port", err, logging.Field{Key: "port", Value: cfg.GRPCPort})
	}

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sigChan
		logger.Info(ctx, "shutting down audit service")
		grpcServer.GracefulStop()
		cancel()
	}()

	logger.Info(ctx, "audit service started", logging.Field{Key: "grpc_port", Value: cfg.GRPCPort})
	if err := grpcServer.Serve(lis); err != nil && err != grpc.ErrServerStopped {
		logger.Fatal(ctx, "gRPC server crashed", err)
	}
	logger.Info(ctx, "audit service stopped")
}
