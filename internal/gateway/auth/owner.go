package auth

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrAccountNotFound = errors.New("account not found")

type AccountOwnerStore interface {
	OwnerOfAccount(ctx context.Context, accountID string) (string, error)
	OwnerOfCard(ctx context.Context, cardID string) (string, error)
}

type PgAccountOwnerStore struct {
	pool *pgxpool.Pool
}

func NewAccountOwnerStore(pool *pgxpool.Pool) *PgAccountOwnerStore {
	return &PgAccountOwnerStore{pool: pool}
}

func (s *PgAccountOwnerStore) OwnerOfAccount(ctx context.Context, accountID string) (string, error) {
	if s == nil || s.pool == nil {
		return "", errors.New("account owner store is not configured")
	}
	var owner string
	err := s.pool.QueryRow(ctx, `SELECT user_id::text FROM accounts WHERE id = $1`, accountID).Scan(&owner)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrAccountNotFound
	}
	if err != nil {
		return "", err
	}
	return owner, nil
}

func (s *PgAccountOwnerStore) OwnerOfCard(ctx context.Context, cardID string) (string, error) {
	if s == nil || s.pool == nil {
		return "", errors.New("account owner store is not configured")
	}
	var owner string
	err := s.pool.QueryRow(ctx, `SELECT a.user_id::text FROM cards c JOIN accounts a ON a.id = c.account_id WHERE c.id = $1`, cardID).Scan(&owner)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrAccountNotFound
	}
	if err != nil {
		return "", err
	}
	return owner, nil
}
