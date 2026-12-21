package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/signal"
	"syscall"

	"grpc-bank/internal/report/config"
	"grpc-bank/internal/report/handler"
	"grpc-bank/internal/report/repository"
	"grpc-bank/internal/report/service"
	"grpc-bank/internal/report/storage"
	reportpb "grpc-bank/pkg/api/report"
	"grpc-bank/pkg/env"
	"grpc-bank/pkg/logging"
	"grpc-bank/pkg/postgres"

	"google.golang.org/grpc"
	"google.golang.org/grpc/reflection"
)

func main() {
	logger := logging.New("report-service")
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

	st, err := storage.NewS3Storage(ctx, storage.S3Config{
		Endpoint:  cfg.S3Endpoint,
		Bucket:    cfg.S3Bucket,
		AccessKey: cfg.S3AccessKey,
		SecretKey: cfg.S3SecretKey,
		UseSSL:    cfg.S3UseSSL,
		Region:    cfg.S3Region,
		PublicURL: cfg.S3PublicBaseURL,
	})
	if err != nil {
		logger.Fatal(ctx, "s3 storage init error", err)
	}
	svc := service.NewReportService(repository.NewReportRepository(pool), st)
	h := handler.NewReportHandler(svc)

	grpcServer := grpc.NewServer(grpc.UnaryInterceptor(logging.UnaryServerInterceptor(logger)))
	reportpb.RegisterReportServiceServer(grpcServer, h)
	reflection.Register(grpcServer)

	lis, err := net.Listen("tcp", fmt.Sprintf(":%s", cfg.GRPCPort))
	if err != nil {
		logger.Fatal(ctx, "failed to listen port", err, logging.Field{Key: "port", Value: cfg.GRPCPort})
	}

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sigChan
		logger.Info(ctx, "shutting down report service")
		grpcServer.GracefulStop()
		cancel()
	}()

	logger.Info(ctx, "report service started", logging.Field{Key: "grpc_port", Value: cfg.GRPCPort})
	if err := grpcServer.Serve(lis); err != nil && err != grpc.ErrServerStopped {
		logger.Fatal(ctx, "gRPC server crashed", err)
	}
	logger.Info(ctx, "report service stopped")
}
