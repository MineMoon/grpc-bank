package logging

import (
	"context"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func firstValue(values []string) string {
	if len(values) == 0 {
		return ""
	}
	return values[0]
}

func UnaryServerInterceptor(logger *Logger) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		correlation := ""
		trace := ""
		if md, ok := metadata.FromIncomingContext(ctx); ok {
			correlation = firstValue(md.Get("x-correlation-id"))
			trace = firstValue(md.Get("x-trace-id"))
		}
		if correlation == "" {
			correlation = NewID()
		}
		if trace == "" {
			trace = NewID()
		}
		ctx = WithTrace(WithCorrelation(ctx, correlation), trace)

		start := time.Now()
		resp, err := handler(ctx, req)
		if logger != nil {
			level := "INFO"
			code := status.Code(err)
			if code == codes.Internal || code == codes.Unknown || code == codes.Unavailable {
				level = "ERROR"
			} else if code != codes.OK {
				level = "WARN"
			}
			logger.write(ctx, level, "grpc request completed", err, []Field{
				{Key: "method", Value: info.FullMethod},
				{Key: "grpc_code", Value: code.String()},
				{Key: "duration_ms", Value: time.Since(start).Milliseconds()},
			})
		}
		return resp, err
	}
}

func UnaryClientInterceptor() grpc.UnaryClientInterceptor {
	return func(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption) error {
		md, _ := metadata.FromOutgoingContext(ctx)
		md = md.Copy()
		if correlation := CorrelationID(ctx); correlation != "" {
			md.Set("x-correlation-id", correlation)
		}
		if trace := TraceID(ctx); trace != "" {
			md.Set("x-trace-id", trace)
		}
		return invoker(metadata.NewOutgoingContext(ctx, md), method, req, reply, cc, opts...)
	}
}
