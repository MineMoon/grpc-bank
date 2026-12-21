package handler

import (
	"context"
	"encoding/json"
	"errors"

	auditservice "grpc-bank/internal/audit/service"
	"grpc-bank/internal/gateway/auth"
	accountpb "grpc-bank/pkg/api/account"
	paymentpb "grpc-bank/pkg/api/payment"
	reportpb "grpc-bank/pkg/api/report"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type Authenticator interface {
	Authenticate(ctx context.Context, login, password string) (string, *auth.User, error)
	ParseToken(tokenStr string) (*auth.Claims, error)
	RevokeToken(ctx context.Context, tokenStr string) error
}

type GatewayHandler struct {
	accountClient  accountpb.AccountServiceClient
	paymentClient  paymentpb.PaymentServiceClient
	reportClient   reportpb.ReportServiceClient
	auditPublisher auditservice.Publisher
	authService    Authenticator
	ownerLookup    auth.AccountOwnerStore
}

func NewGatewayHandler(accountClient accountpb.AccountServiceClient, paymentClient paymentpb.PaymentServiceClient, reportClient reportpb.ReportServiceClient) *GatewayHandler {
	return NewGatewayHandlerWithDeps(accountClient, paymentClient, reportClient, auditservice.NewAsyncPublisher(&auditservice.MockPublisher{}), nil)
}

func NewGatewayHandlerWithAudit(accountClient accountpb.AccountServiceClient, paymentClient paymentpb.PaymentServiceClient, reportClient reportpb.ReportServiceClient, auditPublisher auditservice.Publisher) *GatewayHandler {
	return NewGatewayHandlerWithDeps(accountClient, paymentClient, reportClient, auditPublisher, nil)
}

func NewGatewayHandlerWithDeps(accountClient accountpb.AccountServiceClient, paymentClient paymentpb.PaymentServiceClient, reportClient reportpb.ReportServiceClient, auditPublisher auditservice.Publisher, authService Authenticator, ownerLookups ...auth.AccountOwnerStore) *GatewayHandler {
	if auditPublisher == nil {
		auditPublisher = auditservice.NewAsyncPublisher(&auditservice.MockPublisher{})
	}
	var ownerLookup auth.AccountOwnerStore
	if len(ownerLookups) > 0 {
		ownerLookup = ownerLookups[0]
	}
	return &GatewayHandler{
		accountClient:  accountClient,
		paymentClient:  paymentClient,
		reportClient:   reportClient,
		auditPublisher: auditPublisher,
		authService:    authService,
		ownerLookup:    ownerLookup,
	}
}

func (h *GatewayHandler) publishAudit(r *http.Request, userID, action string, payload string) {
	if h == nil || h.auditPublisher == nil {
		return
	}
	if userID == "" {
		if claims := auth.UserFromContext(r.Context()); claims != nil {
			userID = claims.UserID
		}
	}
	ip := r.RemoteAddr
	h.auditPublisher.Publish(r.Context(), userID, action, ip, r.UserAgent(), payload)
}

// authorizeAccount enforces ownership for CLIENT tokens. Employee roles and
// unauthenticated test handlers keep the previous behavior.
func (h *GatewayHandler) authorizeAccount(w http.ResponseWriter, r *http.Request, accountID string) bool {
	claims := auth.UserFromContext(r.Context())
	if claims == nil || claims.Role != auth.RoleClient {
		return true
	}
	if h.ownerLookup == nil {
		http.Error(w, "account ownership check is unavailable", http.StatusInternalServerError)
		return false
	}
	owner, err := h.ownerLookup.OwnerOfAccount(r.Context(), accountID)
	if errors.Is(err, auth.ErrAccountNotFound) {
		http.Error(w, "account not found", http.StatusNotFound)
		return false
	}
	if err != nil {
		http.Error(w, "account ownership check failed", http.StatusInternalServerError)
		return false
	}
	if !strings.EqualFold(owner, claims.UserID) {
		h.publishAudit(r, claims.UserID, "ACCESS_DENIED", auditPayload("account_id", accountID))
		http.Error(w, "access denied", http.StatusForbidden)
		return false
	}
	return true
}

func (h *GatewayHandler) authorizeCard(w http.ResponseWriter, r *http.Request, cardID string) bool {
	claims := auth.UserFromContext(r.Context())
	if claims == nil || claims.Role != auth.RoleClient {
		return true
	}
	if h.ownerLookup == nil {
		http.Error(w, "card ownership check is unavailable", http.StatusInternalServerError)
		return false
	}
	owner, err := h.ownerLookup.OwnerOfCard(r.Context(), cardID)
	if errors.Is(err, auth.ErrAccountNotFound) {
		http.Error(w, "card not found", http.StatusNotFound)
		return false
	}
	if err != nil {
		http.Error(w, "card ownership check failed", http.StatusInternalServerError)
		return false
	}
	if !strings.EqualFold(owner, claims.UserID) {
		h.publishAudit(r, claims.UserID, "ACCESS_DENIED", auditPayload("card_id", cardID))
		http.Error(w, "access denied", http.StatusForbidden)
		return false
	}
	return true
}

// auditPayload builds a valid JSON object from key/value pairs so audit
// records never fail on quotes or other characters coming from user input.
func auditPayload(kv ...string) string {
	fields := make(map[string]string, len(kv)/2)
	for i := 0; i+1 < len(kv); i += 2 {
		fields[kv[i]] = kv[i+1]
	}
	body, err := json.Marshal(fields)
	if err != nil {
		return "{}"
	}
	return string(body)
}

func (h *GatewayHandler) Login(w http.ResponseWriter, r *http.Request) {
	var req LoginRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	login := strings.TrimSpace(req.Login)
	if login == "" || strings.TrimSpace(req.Password) == "" {
		h.publishAudit(r, "", "LOGIN_FAILED", auditPayload("reason", "missing_credentials"))
		http.Error(w, "login and password are required", http.StatusBadRequest)
		return
	}
	if h.authService == nil {
		h.publishAudit(r, login, "LOGIN_FAILED", auditPayload("reason", "auth_not_configured", "login", login))
		http.Error(w, "authentication is not configured", http.StatusInternalServerError)
		return
	}
	token, user, err := h.authService.Authenticate(r.Context(), login, req.Password)
	if err != nil {
		reason := "invalid_credentials"
		if errors.Is(err, auth.ErrUserInactive) {
			reason = "user_inactive"
		}
		h.publishAudit(r, login, "LOGIN_FAILED", auditPayload("reason", reason, "login", login))
		if errors.Is(err, auth.ErrUserInactive) {
			http.Error(w, "user is inactive", http.StatusForbidden)
			return
		}
		http.Error(w, "invalid login or password", http.StatusUnauthorized)
		return
	}
	userID := login
	if user != nil && user.ID != "" {
		userID = user.ID
	}
	h.publishAudit(r, userID, "LOGIN_SUCCESS", auditPayload("login", login))
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(LoginResponse{Token: token, TokenType: "Bearer", ExpiresIn: 3600})
}

func bearerToken(r *http.Request) string {
	parts := strings.SplitN(strings.TrimSpace(r.Header.Get("Authorization")), " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return ""
	}
	return strings.TrimSpace(parts[1])
}

func (h *GatewayHandler) Logout(w http.ResponseWriter, r *http.Request) {
	token := bearerToken(r)
	if token == "" {
		http.Error(w, "invalid authorization header", http.StatusUnauthorized)
		return
	}
	if h.authService == nil {
		http.Error(w, "authentication is not configured", http.StatusInternalServerError)
		return
	}
	if err := h.authService.RevokeToken(r.Context(), token); err != nil {
		http.Error(w, "logout failed", http.StatusInternalServerError)
		return
	}
	h.publishAudit(r, "", "LOGOUT", auditPayload("status", "SUCCESS"))
	w.WriteHeader(http.StatusNoContent)
}

func (h *GatewayHandler) CreateAccount(w http.ResponseWriter, r *http.Request) {
	var req CreateAccountRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if claims := auth.UserFromContext(r.Context()); claims != nil && claims.Role == auth.RoleClient {
		req.UserId = claims.UserID
	}

	grpcResp, err := h.accountClient.CreateAccount(r.Context(), &accountpb.CreateAccountRequest{
		UserId:   req.UserId,
		Currency: req.Currency,
	})
	if err != nil {
		handleGRPCErr(w, err)
		return
	}

	resp := CreateAccountResponse{
		AccountId:     grpcResp.GetAccountId(),
		AccountNumber: grpcResp.GetAccountNumber(),
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(resp)
}

func (h *GatewayHandler) GetAccount(w http.ResponseWriter, r *http.Request) {
	accountID := chi.URLParam(r, "id")
	if accountID == "" {
		http.Error(w, "account id is required", http.StatusBadRequest)
		return
	}
	if !h.authorizeAccount(w, r, accountID) {
		return
	}

	grpcResp, err := h.accountClient.GetAccount(r.Context(), &accountpb.GetAccountRequest{AccountId: accountID})
	if err != nil {
		handleGRPCErr(w, err)
		return
	}

	resp := AccountResponse{
		AccountId:     grpcResp.GetAccountId(),
		UserId:        grpcResp.GetUserId(),
		AccountNumber: grpcResp.GetAccountNumber(),
		Balance:       grpcResp.GetBalance(),
		Currency:      grpcResp.GetCurrency(),
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

func (h *GatewayHandler) Deposit(w http.ResponseWriter, r *http.Request) {
	var req DepositRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}

	if !h.authorizeAccount(w, r, req.AccountId) {
		return
	}
	grpcResp, err := h.accountClient.Deposit(r.Context(), &accountpb.DepositRequest{
		AccountId: req.AccountId,
		Amount:    req.Amount,
	})
	if err != nil {
		handleGRPCErr(w, err)
		return
	}

	resp := DepositResponse{Status: grpcResp.Status, BalanceAfter: grpcResp.BalanceAfter}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

func (h *GatewayHandler) IssueCard(w http.ResponseWriter, r *http.Request) {
	accountID := chi.URLParam(r, "accountId")
	if accountID == "" {
		http.Error(w, "account id is required", http.StatusBadRequest)
		return
	}
	if !h.authorizeAccount(w, r, accountID) {
		return
	}
	grpcResp, err := h.accountClient.IssueCard(r.Context(), &accountpb.IssueCardRequest{AccountId: accountID})
	if err != nil {
		handleGRPCErr(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	card := toCardResponse(grpcResp.GetCard())
	h.publishAudit(r, "", "CARD_ISSUED", auditPayload("card_id", card.ID, "account_id", card.AccountID, "pan_mask", card.PanMask))
	_ = json.NewEncoder(w).Encode(card)
}

func (h *GatewayHandler) GetCards(w http.ResponseWriter, r *http.Request) {
	accountID := chi.URLParam(r, "accountId")
	if accountID == "" {
		http.Error(w, "account id is required", http.StatusBadRequest)
		return
	}
	if !h.authorizeAccount(w, r, accountID) {
		return
	}
	grpcResp, err := h.accountClient.GetCards(r.Context(), &accountpb.GetCardsRequest{AccountId: accountID})
	if err != nil {
		handleGRPCErr(w, err)
		return
	}
	cards := make([]CardResponse, 0, len(grpcResp.GetCards()))
	for _, c := range grpcResp.GetCards() {
		cards = append(cards, toCardResponse(c))
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(CardsResponse{Cards: cards})
}

func (h *GatewayHandler) BlockCard(w http.ResponseWriter, r *http.Request) {
	cardID := chi.URLParam(r, "id")
	if cardID == "" {
		http.Error(w, "card id is required", http.StatusBadRequest)
		return
	}
	if !h.authorizeCard(w, r, cardID) {
		return
	}
	grpcResp, err := h.accountClient.BlockCard(r.Context(), &accountpb.BlockCardRequest{CardId: cardID})
	if err != nil {
		handleGRPCErr(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	card := toCardResponse(grpcResp.GetCard())
	h.publishAudit(r, "", "CARD_BLOCKED", auditPayload("card_id", card.ID, "account_id", card.AccountID))
	_ = json.NewEncoder(w).Encode(card)
}

func (h *GatewayHandler) GetStatement(w http.ResponseWriter, r *http.Request) {
	accountID := chi.URLParam(r, "id")
	if accountID == "" {
		http.Error(w, "account id is required", http.StatusBadRequest)
		return
	}
	if !h.authorizeAccount(w, r, accountID) {
		return
	}
	start := r.URL.Query().Get("start_date")
	end := r.URL.Query().Get("end_date")
	if start == "" || end == "" {
		http.Error(w, "start_date and end_date are required", http.StatusBadRequest)
		return
	}
	format := r.URL.Query().Get("format")
	if format == "" {
		format = "xlsx"
	}
	if h.reportClient == nil {
		http.Error(w, "report service is unavailable", http.StatusInternalServerError)
		return
	}
	grpcResp, err := h.reportClient.GenerateReport(r.Context(), &reportpb.GenerateReportRequest{
		AccountId: accountID,
		StartDate: start,
		EndDate:   end,
		Format:    format,
	})
	if err != nil {
		handleGRPCErr(w, err)
		return
	}
	resp := StatementResponse{
		AccountID:   grpcResp.GetAccountId(),
		StartDate:   grpcResp.GetStartDate(),
		EndDate:     grpcResp.GetEndDate(),
		DownloadURL: grpcResp.GetDownloadUrl(),
		Format:      grpcResp.GetFormat(),
		Storage:     grpcResp.GetStorage(),
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

func (h *GatewayHandler) CreateTransfer(w http.ResponseWriter, r *http.Request) {
	var req TransferRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if key := strings.TrimSpace(r.Header.Get("X-Idempotency-Key")); key != "" {
		req.IdempotencyKey = key
	}
	if !h.authorizeAccount(w, r, req.FromAccountId) {
		return
	}

	grpcResp, err := h.paymentClient.CreatePayment(r.Context(), &paymentpb.CreatePaymentRequest{
		IdempotencyKey: req.IdempotencyKey,
		FromAccountId:  req.FromAccountId,
		ToAccountId:    req.ToAccountId,
		Amount:         req.Amount,
	})
	if err != nil {
		handleGRPCErr(w, err)
		return
	}

	h.publishAudit(r, "", "TRANSFER_INITIATED", auditPayload(
		"payment_id", grpcResp.GetPaymentId(),
		"from_account_id", req.FromAccountId,
		"to_account_id", req.ToAccountId,
		"amount", req.Amount,
		"idempotency_key", req.IdempotencyKey,
	))
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(TransferResponse{
		PaymentId: grpcResp.GetPaymentId(),
		Status:    grpcResp.GetStatus(),
		CreatedAt: grpcResp.GetCreatedAt(),
	})
}

func toCardResponse(c *accountpb.Card) CardResponse {
	if c == nil {
		return CardResponse{}
	}
	return CardResponse{
		ID:        c.GetId(),
		AccountID: c.GetAccountId(),
		PanMask:   c.GetPanMask(),
		Status:    c.GetStatus(),
		CreatedAt: c.GetCreatedAt(),
	}
}

func handleGRPCErr(w http.ResponseWriter, err error) {
	st, ok := status.FromError(err)
	if !ok {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	switch st.Code() {
	case codes.NotFound:
		http.Error(w, st.Message(), http.StatusNotFound)
	case codes.AlreadyExists:
		http.Error(w, st.Message(), http.StatusConflict)
	case codes.InvalidArgument:
		http.Error(w, st.Message(), http.StatusBadRequest)
	case codes.FailedPrecondition:
		http.Error(w, st.Message(), http.StatusUnprocessableEntity)
	default:
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}
