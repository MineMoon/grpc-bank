package integration

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/segmentio/kafka-go"
)

type fakeAdapter struct {
	calls int
	err   error
}

func (f *fakeAdapter) PostTransfer(context.Context, TransferEvent) (string, error) {
	f.calls++
	if f.err != nil {
		return "", f.err
	}
	return "RECEIPT", nil
}

type fakeWriter struct {
	messages []kafka.Message
}

func (f *fakeWriter) WriteMessages(_ context.Context, msgs ...kafka.Message) error {
	f.messages = append(f.messages, msgs...)
	return nil
}

func eventMessage(t *testing.T, event TransferEvent) kafka.Message {
	t.Helper()
	data, err := json.Marshal(event)
	if err != nil {
		t.Fatalf("marshal event: %v", err)
	}
	return kafka.Message{Key: []byte(event.DedupID()), Value: data, Time: time.Now()}
}

func successEvent() TransferEvent {
	return TransferEvent{
		PaymentID:      "payment-1",
		IdempotencyKey: "key-1",
		FromAccountID:  "from-1",
		ToAccountID:    "to-1",
		Amount:         "10.5000",
		Status:         "SUCCESS",
		CreatedAt:      time.Now().UTC(),
	}
}

func TestProcessorDeduplicatesEvents(t *testing.T) {
	adapter := &fakeAdapter{}
	processor := NewProcessor(adapter, NewInMemoryDedup(), &fakeWriter{}, "dlq")
	msg := eventMessage(t, successEvent())

	for i := 0; i < 2; i++ {
		if err := processor.Handle(context.Background(), msg); err != nil {
			t.Fatalf("handle event: %v", err)
		}
	}
	if adapter.calls != 1 {
		t.Fatalf("expected one adapter call, got %d", adapter.calls)
	}
}

func TestProcessorSendsFailureToDLQ(t *testing.T) {
	adapter := &fakeAdapter{err: errors.New("abs unavailable")}
	dedup := NewInMemoryDedup()
	writer := &fakeWriter{}
	processor := NewProcessor(adapter, dedup, writer, "dlq-topic")
	msg := eventMessage(t, successEvent())

	if err := processor.Handle(context.Background(), msg); err != nil {
		t.Fatalf("handle event: %v", err)
	}
	if len(writer.messages) != 1 || writer.messages[0].Topic != "dlq-topic" {
		t.Fatalf("unexpected dlq messages: %+v", writer.messages)
	}
	fresh, err := dedup.TryMarkProcessed(context.Background(), "payment-1")
	if err != nil || !fresh {
		t.Fatalf("expected dedup record to be released, fresh=%v err=%v", fresh, err)
	}
}

type fakeReader struct {
	msg       kafka.Message
	committed chan kafka.Message
	fetched   bool
}

func (f *fakeReader) FetchMessage(ctx context.Context) (kafka.Message, error) {
	if !f.fetched {
		f.fetched = true
		return f.msg, nil
	}
	<-ctx.Done()
	return kafka.Message{}, ctx.Err()
}

func (f *fakeReader) CommitMessages(ctx context.Context, msgs ...kafka.Message) error {
	select {
	case f.committed <- msgs[0]:
	case <-ctx.Done():
		return ctx.Err()
	}
	return nil
}

func (f *fakeReader) Close() error { return nil }

func TestRunCommitsProcessedMessage(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	committed := make(chan kafka.Message, 1)
	reader := &fakeReader{msg: eventMessage(t, successEvent()), committed: committed}
	processor := NewProcessor(&fakeAdapter{}, NewInMemoryDedup(), &fakeWriter{}, "dlq")

	if err := Run(ctx, reader, processor); err != nil {
		t.Fatalf("run consumer: %v", err)
	}
	select {
	case msg := <-committed:
		if string(msg.Key) != "payment-1" {
			t.Fatalf("unexpected committed key %q", msg.Key)
		}
	default:
		t.Fatal("expected a committed message")
	}
}

func TestProcessorSendsMalformedEventToDLQ(t *testing.T) {
	writer := &fakeWriter{}
	processor := NewProcessor(&fakeAdapter{}, NewInMemoryDedup(), writer, "dlq-topic")
	msg := kafka.Message{Value: []byte(`{"status":"SUCCESS"}`)}

	if err := processor.Handle(context.Background(), msg); err != nil {
		t.Fatalf("handle malformed event: %v", err)
	}
	if len(writer.messages) != 1 {
		t.Fatalf("expected malformed event in dlq, got %d messages", len(writer.messages))
	}
}
