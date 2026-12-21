package logging

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"time"
)

type Field struct {
	Key   string
	Value any
}

type ctxKey string

const (
	correlationKey ctxKey = "correlation_id"
	traceKey       ctxKey = "trace_id"
)

func NewID() string {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("%016x", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf)
}

func WithCorrelation(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, correlationKey, id)
}

func WithTrace(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, traceKey, id)
}

func CorrelationID(ctx context.Context) string {
	if v, ok := ctx.Value(correlationKey).(string); ok {
		return v
	}
	return ""
}

func TraceID(ctx context.Context) string {
	if v, ok := ctx.Value(traceKey).(string); ok {
		return v
	}
	return ""
}

type Logger struct {
	service string
	out     *log.Logger
}

func New(service string) *Logger {
	return NewWithWriter(service, os.Stdout)
}

func NewWithWriter(service string, w io.Writer) *Logger {
	return &Logger{service: service, out: log.New(w, "", 0)}
}

func (l *Logger) Info(ctx context.Context, message string, fields ...Field) {
	l.write(ctx, "INFO", message, nil, fields)
}

func (l *Logger) Warn(ctx context.Context, message string, err error, fields ...Field) {
	l.write(ctx, "WARN", message, err, fields)
}

func (l *Logger) Error(ctx context.Context, message string, err error, fields ...Field) {
	l.write(ctx, "ERROR", message, err, fields)
}

func (l *Logger) Fatal(ctx context.Context, message string, err error, fields ...Field) {
	l.Error(ctx, message, err, fields...)
	os.Exit(1)
}

func (l *Logger) write(ctx context.Context, level, message string, err error, fields []Field) {
	record := map[string]any{
		"timestamp":      time.Now().UTC().Format(time.RFC3339Nano),
		"service_name":   l.service,
		"trace_id":       TraceID(ctx),
		"correlation_id": CorrelationID(ctx),
		"level":          level,
		"message":        message,
	}
	if err != nil {
		record["error_details"] = err.Error()
	}
	for _, field := range fields {
		if field.Key != "" {
			record[field.Key] = field.Value
		}
	}
	data, marshalErr := json.Marshal(record)
	if marshalErr != nil {
		data = []byte(fmt.Sprintf(`{"timestamp":%q,"service_name":%q,"level":"ERROR","message":"log marshal failed","error_details":%q}`,
			time.Now().UTC().Format(time.RFC3339Nano), l.service, marshalErr.Error()))
	}
	l.out.Println(string(data))
}
