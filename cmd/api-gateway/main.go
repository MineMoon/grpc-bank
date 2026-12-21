package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	auditpublisher "grpc-bank/internal/audit/publisher"
	auditservice "grpc-bank/internal/audit/service"
	"grpc-bank/internal/gateway/auth"
	"grpc-bank/internal/gateway/config"
	"grpc-bank/internal/gateway/handler"
	accountpb "grpc-bank/pkg/api/account"
	auditpb "grpc-bank/pkg/api/audit"
	paymentpb "grpc-bank/pkg/api/payment"
	reportpb "grpc-bank/pkg/api/report"
	"grpc-bank/pkg/env"
	"grpc-bank/pkg/logging"
	"grpc-bank/pkg/postgres"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

func main() {
	logger := logging.New("api-gateway")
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
		logger.Fatal(ctx, "postgres connect error", err)
	}
	defer dbPool.Close()

	blacklist := auth.NewRedisBlacklist(cfg.RedisAddr)
	if err := blacklist.Ping(ctx); err != nil {
		logger.Fatal(ctx, "redis blacklist error", err)
	}
	defer func() { _ = blacklist.Close() }()

	authSvc := auth.NewServiceWithBlacklist(dbPool, cfg.JWTSecret, cfg.JWTTTL, blacklist)
	ownerLookup := auth.NewAccountOwnerStore(dbPool)

	accConn, err := grpc.NewClient(cfg.AccountServiceAddr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithUnaryInterceptor(logging.UnaryClientInterceptor()),
	)
	if err != nil {
		logger.Fatal(ctx, "failed to connect to account service", err)
	}
	defer func() { _ = accConn.Close() }()
	accClient := accountpb.NewAccountServiceClient(accConn)

	payConn, err := grpc.NewClient(cfg.PaymentServiceAddr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithUnaryInterceptor(logging.UnaryClientInterceptor()),
	)
	if err != nil {
		logger.Fatal(ctx, "failed to connect to payment service", err)
	}
	defer func() { _ = payConn.Close() }()
	payClient := paymentpb.NewPaymentServiceClient(payConn)

	repConn, err := grpc.NewClient(cfg.ReportServiceAddr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithUnaryInterceptor(logging.UnaryClientInterceptor()),
	)
	if err != nil {
		logger.Fatal(ctx, "failed to connect to report service", err)
	}
	defer func() { _ = repConn.Close() }()
	reportClient := reportpb.NewReportServiceClient(repConn)

	auditConn, err := grpc.NewClient(cfg.AuditServiceAddr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithUnaryInterceptor(logging.UnaryClientInterceptor()),
	)
	if err != nil {
		logger.Fatal(ctx, "failed to connect to audit service", err)
	}
	defer func() { _ = auditConn.Close() }()
	auditClient := auditpb.NewAuditServiceClient(auditConn)

	h := handler.NewGatewayHandlerWithDeps(accClient, payClient, reportClient,
		auditservice.NewAsyncPublisher(auditpublisher.NewGRPCPublisher(auditClient)), authSvc, ownerLookup)
	r := logging.HTTPMiddleware(logger, handler.NewRouterWithAuth(h, authSvc))

	srv := &http.Server{
		Addr:    fmt.Sprintf(":%s", cfg.HTTPPort),
		Handler: r,
	}

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)

	go func() {
		<-sigChan
		logger.Info(ctx, "shutting down api gateway")
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer shutdownCancel()
		_ = srv.Shutdown(shutdownCtx)
	}()

	logger.Info(ctx, "api gateway started", logging.Field{Key: "http_port", Value: cfg.HTTPPort})
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		logger.Fatal(ctx, "http server crashed", err)
	}
	logger.Info(ctx, "api gateway stopped")
}
