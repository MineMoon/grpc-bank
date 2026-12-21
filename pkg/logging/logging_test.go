package logging

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

func TestLoggerWritesJSONFields(t *testing.T) {
	var buf bytes.Buffer
	logger := NewWithWriter("api-gateway", &buf)
	ctx := WithTrace(WithCorrelation(context.Background(), "corr-1"), "trace-1")
	logger.Error(ctx, "request failed", errors.New("boom"), Field{Key: "status", Value: 500})

	var record map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(buf.Bytes()), &record); err != nil {
		t.Fatalf("decode log record: %v", err)
	}
	if record["service_name"] != "api-gateway" || record["trace_id"] != "trace-1" || record["correlation_id"] != "corr-1" {
		t.Fatalf("unexpected log fields: %#v", record)
	}
	if record["level"] != "ERROR" || record["message"] != "request failed" || record["error_details"] != "boom" {
		t.Fatalf("unexpected log content: %#v", record)
	}
}

func TestHTTPMiddlewarePropagatesCorrelation(t *testing.T) {
	logger := NewWithWriter("api-gateway", &bytes.Buffer{})
	handler := HTTPMiddleware(logger, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := CorrelationID(r.Context()); got != "corr-2" {
			t.Errorf("unexpected correlation id %q", got)
		}
		if TraceID(r.Context()) == "" {
			t.Error("expected a trace id")
		}
		w.WriteHeader(http.StatusCreated)
	}))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/health", nil)
	req.Header.Set(CorrelationHeader, "corr-2")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Header().Get(CorrelationHeader) != "corr-2" {
		t.Fatalf("missing correlation header: %q", rec.Header().Get(CorrelationHeader))
	}
	if rec.Code != http.StatusCreated {
		t.Fatalf("unexpected status %d", rec.Code)
	}
}

func TestUnaryClientInterceptorAddsMetadata(t *testing.T) {
	var captured metadata.MD
	invoker := func(ctx context.Context, _ string, _, _ any, _ *grpc.ClientConn, _ ...grpc.CallOption) error {
		captured, _ = metadata.FromOutgoingContext(ctx)
		return nil
	}
	ctx := WithTrace(WithCorrelation(context.Background(), "corr-3"), "trace-3")
	err := UnaryClientInterceptor()(ctx, "/test", nil, nil, nil, invoker)
	if err != nil {
		t.Fatalf("invoke: %v", err)
	}
	if firstValue(captured.Get("x-correlation-id")) != "corr-3" || firstValue(captured.Get("x-trace-id")) != "trace-3" {
		t.Fatalf("missing metadata: %#v", captured)
	}
}

func TestUnaryServerInterceptorReadsMetadata(t *testing.T) {
	var buf bytes.Buffer
	logger := NewWithWriter("account-service", &buf)
	md := metadata.Pairs("x-correlation-id", "corr-4", "x-trace-id", "trace-4")
	ctx := metadata.NewIncomingContext(context.Background(), md)
	handler := func(ctx context.Context, _ any) (any, error) {
		if CorrelationID(ctx) != "corr-4" || TraceID(ctx) != "trace-4" {
			t.Errorf("unexpected context ids: %q %q", CorrelationID(ctx), TraceID(ctx))
		}
		return nil, nil
	}
	_, err := UnaryServerInterceptor(logger)(ctx, nil, &grpc.UnaryServerInfo{FullMethod: "/test"}, handler)
	if err != nil {
		t.Fatalf("handle: %v", err)
	}
	if !bytes.Contains(buf.Bytes(), []byte("corr-4")) {
		t.Fatalf("log record lacks correlation id: %s", buf.String())
	}
}
