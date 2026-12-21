package repository

import (
	"context"
	"fmt"
	"net"
	"strings"

	"grpc-bank/internal/audit/domain"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

type AuditRepository struct {
	pool *pgxpool.Pool
}

func NewAuditRepository(pool *pgxpool.Pool) *AuditRepository {
	return &AuditRepository{pool: pool}
}

func (r *AuditRepository) AppendEvent(ctx context.Context, event *domain.AuditEvent) error {
	query := `
		INSERT INTO audit_events (user_id, actor, action, ip_address, user_agent, payload)
		VALUES (NULLIF($1, '')::uuid, NULLIF($2, ''), $3, NULLIF($4, '')::inet, NULLIF($5, ''), $6::jsonb)
		RETURNING id, created_at;
	`
	payload := event.Payload
	if payload == "" {
		payload = "{}"
	}
	args := []any{
		uuidOrEmpty(event.UserID),
		strings.TrimSpace(event.Actor),
		event.Action,
		ipOrEmpty(event.IPAddress),
		strings.TrimSpace(event.UserAgent),
		payload,
	}
	if err := r.pool.QueryRow(ctx, query, args...).Scan(&event.ID, &event.CreatedAt); err != nil {
		return fmt.Errorf("append audit event: %w", err)
	}
	return nil
}

// uuidOrEmpty drops identifiers that are not UUIDs (for example a login from a
// failed authentication attempt) so the cast in the INSERT cannot fail. The
// original value is still kept in the actor column.
func uuidOrEmpty(value string) string {
	value = strings.TrimSpace(value)
	if _, err := uuid.Parse(value); err != nil {
		return ""
	}
	return value
}

// ipOrEmpty accepts both a bare address and the host:port form produced by
// http.Request.RemoteAddr. Invalid values are stored as NULL instead of
// failing the whole audit write.
func ipOrEmpty(value string) string {
	value = strings.TrimSpace(value)
	if host, _, err := net.SplitHostPort(value); err == nil {
		value = host
	}
	if zone := strings.IndexByte(value, '%'); zone >= 0 {
		value = value[:zone]
	}
	if net.ParseIP(value) == nil {
		return ""
	}
	return value
}
