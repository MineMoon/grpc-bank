package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/signal"
	"syscall"

	"grpc-bank/internal/account/config"
	"grpc-bank/internal/account/handler"
	"grpc-bank/internal/account/repository"
	"grpc-bank/internal/account/service"
	accountpb "grpc-bank/pkg/api/account"
	"grpc-bank/pkg/env"
	"grpc-bank/pkg/logging"
	"grpc-bank/pkg/postgres"

	"google.golang.org/grpc"
	"google.golang.org/grpc/reflection"
)

func main() {
	logger := logging.New("account-service")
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
	logger.Info(ctx, "postgres pool ready", logging.Field{Key: "database", Value: "accounts_db"})

	accountRepo := repository.NewAccountReposiroty(dbPool)
	accountService := service.NewAccountService(accountRepo)
	accountHandler := handler.NewAccountHandler(accountService)

	lis, err := net.Listen("tcp", fmt.Sprintf(":%s", cfg.GRPCPort))
	if err != nil {
		logger.Fatal(ctx, "tcp port open error", err, logging.Field{Key: "port", Value: cfg.GRPCPort})
	}

	grpcServer := grpc.NewServer(grpc.UnaryInterceptor(logging.UnaryServerInterceptor(logger)))
	accountpb.RegisterAccountServiceServer(grpcServer, accountHandler)
	reflection.Register(grpcServer)

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sigChan
		logger.Info(ctx, "termination signal received")
		grpcServer.GracefulStop()
		cancel()
	}()

	logger.Info(ctx, "account service started", logging.Field{Key: "grpc_port", Value: cfg.GRPCPort})
	if err := grpcServer.Serve(lis); err != nil && err != grpc.ErrServerStopped {
		logger.Fatal(ctx, "gRPC server crashed", err)
	}
	logger.Info(ctx, "account service stopped")
}
