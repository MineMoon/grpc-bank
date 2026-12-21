package repository

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5/pgxpool"
)

type ProcessedEventRepository struct {
	pool *pgxpool.Pool
}

func NewProcessedEventRepository(pool *pgxpool.Pool) *ProcessedEventRepository {
	return &ProcessedEventRepository{pool: pool}
}

func (r *ProcessedEventRepository) TryMarkProcessed(ctx context.Context, eventID string) (bool, error) {
	if r == nil || r.pool == nil {
		return false, errors.New("processed event repository is not configured")
	}
	tag, err := r.pool.Exec(ctx, `
		INSERT INTO integration_processed_events (event_id)
		VALUES ($1)
		ON CONFLICT (event_id) DO NOTHING;
	`, eventID)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

func (r *ProcessedEventRepository) Forget(ctx context.Context, eventID string) error {
	if r == nil || r.pool == nil {
		return errors.New("processed event repository is not configured")
	}
	_, err := r.pool.Exec(ctx, `DELETE FROM integration_processed_events WHERE event_id = $1`, eventID)
	return err
}
