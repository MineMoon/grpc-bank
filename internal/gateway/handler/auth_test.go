package handler

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"grpc-bank/internal/gateway/auth"
	accountpb "grpc-bank/pkg/api/account"

	"github.com/go-chi/chi/v5"
	"github.com/golang-jwt/jwt/v5"
)

type fakeAuthenticator struct {
	revoked   string
	revokeErr error
}

func (f *fakeAuthenticator) Authenticate(context.Context, string, string) (string, *auth.User, error) {
	return "token", &auth.User{ID: "user-1", Role: auth.RoleClient}, nil
}

func (f *fakeAuthenticator) ParseToken(string) (*auth.Claims, error) {
	return &auth.Claims{UserID: "user-1", Role: auth.RoleClient}, nil
}

func (f *fakeAuthenticator) RevokeToken(_ context.Context, token string) error {
	f.revoked = token
	return f.revokeErr
}

type fakeOwnerStore struct {
	accounts map[string]string
	cards    map[string]string
}

func (f *fakeOwnerStore) OwnerOfAccount(_ context.Context, accountID string) (string, error) {
	owner, ok := f.accounts[accountID]
	if !ok {
		return "", auth.ErrAccountNotFound
	}
	return owner, nil
}

func (f *fakeOwnerStore) OwnerOfCard(_ context.Context, cardID string) (string, error) {
	owner, ok := f.cards[cardID]
	if !ok {
		return "", auth.ErrAccountNotFound
	}
	return owner, nil
}

func TestLogoutRevokesToken(t *testing.T) {
	authenticator := &fakeAuthenticator{}
	h, _, _, _ := newGatewayHandler()
	h.authService = authenticator

	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
	req.Header.Set("Authorization", "Bearer token-to-revoke")
	rec := httptest.NewRecorder()
	h.Logout(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d: %s", rec.Code, rec.Body.String())
	}
	if authenticator.revoked != "token-to-revoke" {
		t.Fatalf("expected revoked token, got %q", authenticator.revoked)
	}
}

func TestLogoutRejectsMissingToken(t *testing.T) {
	h, _, _, _ := newGatewayHandler()
	h.authService = &fakeAuthenticator{}
	rec := doRequest(h.Logout, http.MethodPost, "/api/v1/auth/logout", "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", rec.Code)
	}
}

func TestGetAccountRejectsForeignAccountForClient(t *testing.T) {
	h, accountClient, _, _ := newGatewayHandler()
	h.ownerLookup = &fakeOwnerStore{accounts: map[string]string{"acc-1": "user-1"}}
	accountClient.getResp = &accountpb.GetAccountResponse{AccountId: "acc-1"}

	router := chi.NewRouter()
	router.Get("/api/v1/accounts/{id}", h.GetAccount)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/acc-1", nil)
	req = req.WithContext(auth.WithUser(req.Context(), &auth.Claims{
		UserID: "user-2",
		Role:   auth.RoleClient,
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
		},
	}))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestLogoutPropagatesRevokeError(t *testing.T) {
	h, _, _, _ := newGatewayHandler()
	h.authService = &fakeAuthenticator{revokeErr: errors.New("redis unavailable")}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
	req.Header.Set("Authorization", "Bearer token")
	rec := httptest.NewRecorder()
	h.Logout(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d", rec.Code)
	}
}
