package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/shopspring/decimal"
)

// TransferEvent mirrors the JSON published by Payment Service.
type TransferEvent struct {
	PaymentID      string    `json:"payment_id"`
	IdempotencyKey string    `json:"idempotency_key"`
	FromAccountID  string    `json:"from_account_id"`
	ToAccountID    string    `json:"to_account_id"`
	Amount         string    `json:"amount"`
	Status         string    `json:"status"`
	CreatedAt      time.Time `json:"created_at"`
}

func (e TransferEvent) DedupID() string {
	if e.PaymentID != "" {
		return e.PaymentID
	}
	return e.IdempotencyKey
}

func DecodeEvent(data []byte) (TransferEvent, error) {
	var event TransferEvent
	if err := json.Unmarshal(data, &event); err != nil {
		return event, fmt.Errorf("decode transfer event: %w", err)
	}
	if event.DedupID() == "" {
		return event, fmt.Errorf("transfer event has no payment_id or idempotency_key")
	}
	if _, err := decimal.NewFromString(event.Amount); err != nil {
		return event, fmt.Errorf("invalid transfer amount: %w", err)
	}
	return event, nil
}

// Adapter isolates bank-specific formats from the rest of the service.
type Adapter interface {
	PostTransfer(ctx context.Context, event TransferEvent) (string, error)
}

// MockAdapter stands in for the ISO 20022 / УФЭБС gateway used in the demo.
type MockAdapter struct{}

func (MockAdapter) PostTransfer(_ context.Context, event TransferEvent) (string, error) {
	if event.Status != "SUCCESS" {
		return "", fmt.Errorf("event status %q is not postable", event.Status)
	}
	return "MOCK-" + event.DedupID(), nil
}
