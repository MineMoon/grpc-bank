package domain

import "time"

type AuditEvent struct {
	ID        int64
	UserID    string
	Actor     string
	Action    string
	IPAddress string
	UserAgent string
	Payload   string
	CreatedAt time.Time
}
