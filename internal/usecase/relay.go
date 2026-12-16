package usecase

import (
	"context"
	"log/slog"
	"time"

	"github.com/google/uuid"
)

// OutboxMessage is one saved event waiting to be published.
type OutboxMessage struct {
	// ID is the event's eventId. The publisher sends it as Nats-Msg-Id, so
	// JetStream drops a second copy of the same message.
	ID      uuid.UUID
	Subject string
	Payload []byte
}

// Outbox reads the events that are waiting to be published. The PostgreSQL
// adapter implements it.
type Outbox interface {
	// PublishPending passes up to limit unpublished messages, oldest first, to
	// publish and marks the ones it accepted as published. It stops at the
	// first message publish fails on, so that one and the later ones are
	// tried again next time. It returns how many it marked.
	PublishPending(ctx context.Context, limit int, publish func(context.Context, OutboxMessage) error) (int, error)
}

// Publisher sends one message to the broker and waits until the broker has
// stored it. The NATS adapter implements it.
type Publisher interface {
	Publish(ctx context.Context, message OutboxMessage) error
}

// Relay moves events from the outbox to the broker. It runs in the
// background for as long as the service runs. If NATS is down, the events
// wait in the outbox and go out once it's back, so the till keeps working.
type Relay struct {
	outbox    Outbox
	publisher Publisher
	logger    *slog.Logger
	// Interval is how long Run waits when the outbox is empty or publishing
	// failed.
	Interval time.Duration
	// BatchSize is how many messages Run publishes per database transaction.
	BatchSize int
}

func NewRelay(outbox Outbox, publisher Publisher, logger *slog.Logger) *Relay {
	return &Relay{outbox: outbox, publisher: publisher, logger: logger, Interval: time.Second, BatchSize: 100}
}

// Run publishes pending events until ctx is cancelled. When a batch is full
// it goes on right away, because more are probably waiting; otherwise it
// waits Interval before looking again.
func (r *Relay) Run(ctx context.Context) {
	for {
		published, err := r.outbox.PublishPending(ctx, r.BatchSize, r.publisher.Publish)
		if published > 0 {
			r.logger.DebugContext(ctx, "events published", slog.Int("count", published))
		}
		if err != nil && ctx.Err() == nil {
			r.logger.WarnContext(ctx, "publishing events failed; retrying", slog.Any("error", err))
		}
		if err == nil && published == r.BatchSize {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(r.Interval):
		}
	}
}
