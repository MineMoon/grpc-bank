package logging

import (
	"net/http"
	"strings"
	"time"
)

const CorrelationHeader = "X-Correlation-ID"

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (w *statusRecorder) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusRecorder) Write(data []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(data)
}

func HTTPMiddleware(logger *Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		correlation := strings.TrimSpace(r.Header.Get(CorrelationHeader))
		if correlation == "" {
			correlation = NewID()
		}
		ctx := WithTrace(WithCorrelation(r.Context(), correlation), NewID())
		w.Header().Set(CorrelationHeader, correlation)

		recorder := &statusRecorder{ResponseWriter: w}
		start := time.Now()
		next.ServeHTTP(recorder, r.WithContext(ctx))
		status := recorder.status
		if status == 0 {
			status = http.StatusOK
		}
		if logger != nil {
			logger.Info(ctx, "http request completed",
				Field{Key: "method", Value: r.Method},
				Field{Key: "path", Value: r.URL.Path},
				Field{Key: "status", Value: status},
				Field{Key: "duration_ms", Value: time.Since(start).Milliseconds()},
			)
		}
	})
}
