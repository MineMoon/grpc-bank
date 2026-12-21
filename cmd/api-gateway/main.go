package main

import (
	"context"
	"fmt"
	"log"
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
	"grpc-bank/pkg/postgres"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

func main() {
	if err := env.Load(env.File()); err != nil {
		log.Fatalf("env load error: %v", err)
	}

	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("config load error: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	dbPool, err := postgres.NewPGXPool(ctx, cfg.DBURL)
	if err != nil {
		log.Fatalf("postgres connect error: %v", err)
	}
	defer dbPool.Close()

	blacklist := auth.NewRedisBlacklist(cfg.RedisAddr)
	if err := blacklist.Ping(ctx); err != nil {
		log.Fatalf("redis blacklist error: %v", err)
	}
	defer func() { _ = blacklist.Close() }()

	authSvc := auth.NewServiceWithBlacklist(dbPool, cfg.JWTSecret, cfg.JWTTTL, blacklist)
	ownerLookup := auth.NewAccountOwnerStore(dbPool)

	accConn, err := grpc.NewClient(cfg.AccountServiceAddr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		log.Fatalf("failed to connect to account service: %v", err)
	}
	defer func() { _ = accConn.Close() }()
	accClient := accountpb.NewAccountServiceClient(accConn)

	payConn, err := grpc.NewClient(cfg.PaymentServiceAddr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		log.Fatalf("failed to connect to payment service: %v", err)
	}
	defer func() { _ = payConn.Close() }()
	payClient := paymentpb.NewPaymentServiceClient(payConn)

	repConn, err := grpc.NewClient(cfg.ReportServiceAddr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		log.Fatalf("failed to connect to report service: %v", err)
	}
	defer func() { _ = repConn.Close() }()
	reportClient := reportpb.NewReportServiceClient(repConn)

	auditConn, err := grpc.NewClient(cfg.AuditServiceAddr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		log.Fatalf("failed to connect to audit service: %v", err)
	}
	defer func() { _ = auditConn.Close() }()
	auditClient := auditpb.NewAuditServiceClient(auditConn)

	h := handler.NewGatewayHandlerWithDeps(accClient, payClient, reportClient, auditservice.NewAsyncPublisher(auditpublisher.NewGRPCPublisher(auditClient)), authSvc, ownerLookup)
	r := handler.NewRouterWithAuth(h, authSvc)

	srv := &http.Server{
		Addr:    fmt.Sprintf(":%s", cfg.HTTPPort),
		Handler: r,
	}

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)

	go func() {
		<-sigChan
		log.Println("Shutting down API Gateway...")
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}()

	log.Printf("API Gateway successfully started on HTTP port :%s\n", cfg.HTTPPort)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("HTTP server crashed: %v", err)
	}
	log.Println("API Gateway stopped correctly.")
}
