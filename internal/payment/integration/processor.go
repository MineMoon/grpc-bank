package integration

import (
	"context"
	"fmt"
	"time"

	"github.com/segmentio/kafka-go"
)

// DedupStore makes retries safe for at-least-once delivery.
type DedupStore interface {
	TryMarkProcessed(ctx context.Context, eventID string) (bool, error)
	Forget(ctx context.Context, eventID string) error
}

type InMemoryDedup struct {
	seen map[string]struct{}
}

func NewInMemoryDedup() *InMemoryDedup {
	return &InMemoryDedup{seen: make(map[string]struct{})}
}

func (d *InMemoryDedup) TryMarkProcessed(_ context.Context, eventID string) (bool, error) {
	if _, ok := d.seen[eventID]; ok {
		return false, nil
	}
	d.seen[eventID] = struct{}{}
	return true, nil
}

func (d *InMemoryDedup) Forget(_ context.Context, eventID string) error {
	delete(d.seen, eventID)
	return nil
}

type MessageWriter interface {
	WriteMessages(ctx context.Context, msgs ...kafka.Message) error
}

type Processor struct {
	adapter  Adapter
	dedup    DedupStore
	dlq      MessageWriter
	dlqTopic string
}

func NewProcessor(adapter Adapter, dedup DedupStore, dlq MessageWriter, dlqTopic string) *Processor {
	return &Processor{adapter: adapter, dedup: dedup, dlq: dlq, dlqTopic: dlqTopic}
}

// Handle validates, deduplicates, and posts one message. A failed post goes
// to the DLQ; the caller must not commit the source offset until Handle returns nil.
func (p *Processor) Handle(ctx context.Context, msg kafka.Message) error {
	event, err := DecodeEvent(msg.Value)
	if err != nil {
		return p.toDLQ(ctx, msg, err)
	}
	eventID := event.DedupID()
	fresh, err := p.dedup.TryMarkProcessed(ctx, eventID)
	if err != nil {
		return err
	}
	if !fresh {
		return nil
	}
	_, err = p.adapter.PostTransfer(ctx, event)
	if err == nil {
		return nil
	}
	if forgetErr := p.dedup.Forget(ctx, eventID); forgetErr != nil {
		return fmt.Errorf("release dedup record: %w (post error: %v)", forgetErr, err)
	}
	return p.toDLQ(ctx, msg, err)
}

func (p *Processor) toDLQ(ctx context.Context, msg kafka.Message, cause error) error {
	if p.dlq == nil || p.dlqTopic == "" {
		return fmt.Errorf("process transfer event: %w", cause)
	}
	dlqMsg := msg
	dlqMsg.Topic = p.dlqTopic
	dlqMsg.Headers = append(append([]kafka.Header(nil), msg.Headers...), kafka.Header{Key: "error", Value: []byte(cause.Error())})
	if err := p.dlq.WriteMessages(ctx, dlqMsg); err != nil {
		return fmt.Errorf("publish to dlq: %w (original error: %v)", err, cause)
	}
	return nil
}

type MessageReader interface {
	FetchMessage(ctx context.Context) (kafka.Message, error)
	CommitMessages(ctx context.Context, msgs ...kafka.Message) error
	Close() error
}

// Run consumes until the context is cancelled. Offsets are committed only
// after successful processing, preserving at-least-once delivery.
func Run(ctx context.Context, reader MessageReader, processor *Processor) error {
	if reader == nil {
		return fmt.Errorf("kafka reader is not configured")
	}
	defer func() { _ = reader.Close() }()
	for {
		msg, err := reader.FetchMessage(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("fetch transfer event: %w", err)
		}
		if err := processor.Handle(ctx, msg); err != nil {
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(200 * time.Millisecond):
				continue
			}
		}
		if err := reader.CommitMessages(ctx, msg); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("commit transfer event: %w", err)
		}
	}
}
