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
}

type GatewayHandler struct {
	accountClient  accountpb.AccountServiceClient
	paymentClient  paymentpb.PaymentServiceClient
	reportClient   reportpb.ReportServiceClient
	auditPublisher auditservice.Publisher
	authService    Authenticator
}

func NewGatewayHandler(accountClient accountpb.AccountServiceClient, paymentClient paymentpb.PaymentServiceClient, reportClient reportpb.ReportServiceClient) *GatewayHandler {
	return NewGatewayHandlerWithDeps(accountClient, paymentClient, reportClient, auditservice.NewAsyncPublisher(&auditservice.MockPublisher{}), nil)
}

func NewGatewayHandlerWithAudit(accountClient accountpb.AccountServiceClient, paymentClient paymentpb.PaymentServiceClient, reportClient reportpb.ReportServiceClient, auditPublisher auditservice.Publisher) *GatewayHandler {
	return NewGatewayHandlerWithDeps(accountClient, paymentClient, reportClient, auditPublisher, nil)
}

func NewGatewayHandlerWithDeps(accountClient accountpb.AccountServiceClient, paymentClient paymentpb.PaymentServiceClient, reportClient reportpb.ReportServiceClient, auditPublisher auditservice.Publisher, authService Authenticator) *GatewayHandler {
	if auditPublisher == nil {
		auditPublisher = auditservice.NewAsyncPublisher(&auditservice.MockPublisher{})
	}
	return &GatewayHandler{
		accountClient:  accountClient,
		paymentClient:  paymentClient,
		reportClient:   reportClient,
		auditPublisher: auditPublisher,
		authService:    authService,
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

func (h *GatewayHandler) CreateAccount(w http.ResponseWriter, r *http.Request) {
	var req CreateAccountRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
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
