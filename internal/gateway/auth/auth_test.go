package auth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

type memoryBlacklist struct {
	revoked map[string]time.Duration
}

func (m *memoryBlacklist) Revoke(_ context.Context, tokenID string, ttl time.Duration) error {
	if m.revoked == nil {
		m.revoked = make(map[string]time.Duration)
	}
	m.revoked[tokenID] = ttl
	return nil
}

func (m *memoryBlacklist) IsRevoked(_ context.Context, tokenID string) (bool, error) {
	_, ok := m.revoked[tokenID]
	return ok, nil
}

func signedToken(t *testing.T, secret, role string, exp time.Time) string {
	t.Helper()
	claims := Claims{
		UserID: "00000000-0000-0000-0000-000000000001",
		Role:   role,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   "00000000-0000-0000-0000-000000000001",
			Issuer:    "grpc-bank-gateway",
			ExpiresAt: jwt.NewNumericDate(exp),
		},
	}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(secret))
	if err != nil {
		t.Fatalf("sign token: %v", err)
	}
	return token
}

func TestParseTokenChecksBlacklist(t *testing.T) {
	blacklist := &memoryBlacklist{}
	svc := NewServiceWithBlacklist(nil, "secret", time.Hour, blacklist)
	token := signedToken(t, "secret", RoleClient, time.Now().Add(time.Hour))

	claims, err := svc.ParseToken(token)
	if err != nil {
		t.Fatalf("unexpected parse error: %v", err)
	}
	if claims.Role != RoleClient || claims.UserID == "" {
		t.Fatalf("unexpected claims: %+v", claims)
	}

	if err := svc.RevokeToken(context.Background(), token); err != nil {
		t.Fatalf("revoke token: %v", err)
	}
	if _, err := svc.ParseToken(token); !errors.Is(err, ErrTokenRevoked) {
		t.Fatalf("expected revoked token error, got %v", err)
	}
}

func TestMiddlewareRejectsRevokedToken(t *testing.T) {
	blacklist := &memoryBlacklist{}
	svc := NewServiceWithBlacklist(nil, "secret", time.Hour, blacklist)
	token := signedToken(t, "secret", RoleClient, time.Now().Add(time.Hour))
	if err := svc.RevokeToken(context.Background(), token); err != nil {
		t.Fatalf("revoke token: %v", err)
	}

	handler := Middleware(svc)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", rec.Code)
	}
}

func TestRequireRole(t *testing.T) {
	claims := &Claims{UserID: "user-1", Role: RoleClient}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/transfers", nil)
	req = req.WithContext(WithUser(req.Context(), claims))
	rec := httptest.NewRecorder()

	RequireRole(RoleOperator, RoleAdmin)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})).ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d", rec.Code)
	}
}
