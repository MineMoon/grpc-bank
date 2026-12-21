package service

import (
	"context"
	"testing"
	"time"

	"grpc-bank/internal/audit/domain"
)

type fakeAuditRepository struct {
	event *domain.AuditEvent
}

func (f *fakeAuditRepository) AppendEvent(_ context.Context, event *domain.AuditEvent) error {
	f.event = event
	return nil
}

func TestAuditServiceLogEventKeepsActorAndUserAgent(t *testing.T) {
	repo := &fakeAuditRepository{}
	svc := NewAuditService(repo)

	event, err := svc.LogEvent(
		context.Background(),
		"demo",
		"LOGIN_FAILED",
		"127.0.0.1:54321",
		"curl/8.0",
		`{"reason":"invalid_credentials"}`,
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if repo.event != event {
		t.Fatal("expected the event to be passed to the repository")
	}
	if event.Actor != "demo" {
		t.Fatalf("expected actor demo, got %q", event.Actor)
	}
	if event.UserAgent != "curl/8.0" {
		t.Fatalf("expected user agent curl/8.0, got %q", event.UserAgent)
	}
	if event.Action != "LOGIN_FAILED" || event.IPAddress != "127.0.0.1:54321" {
		t.Fatalf("unexpected event: %+v", event)
	}
}

type channelPublisher struct {
	events chan domain.AuditEvent
}

func (p *channelPublisher) Publish(_ context.Context, userID, action, ipAddress, userAgent, payloadJSON string) {
	p.events <- domain.AuditEvent{
		UserID: userID, Actor: userID, Action: action,
		IPAddress: ipAddress, UserAgent: userAgent, Payload: payloadJSON,
	}
}

func TestAsyncPublisherForwardsEveryField(t *testing.T) {
	sink := &channelPublisher{events: make(chan domain.AuditEvent, 1)}
	p := NewAsyncPublisher(sink)

	p.Publish(context.Background(), "demo", "CARD_ISSUED", "127.0.0.1", "UA", `{"card_id":"c-1"}`)

	var got domain.AuditEvent
	select {
	case got = <-sink.events:
	case <-time.After(time.Second):
		t.Fatal("async publisher did not deliver the event")
	}
	if got.Actor != "demo" || got.UserAgent != "UA" || got.Payload != `{"card_id":"c-1"}` {
		t.Fatalf("unexpected event: %+v", got)
	}
}
