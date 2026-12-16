package usecase

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

// memoryOutbox behaves like the outbox table: PublishPending hands out the
// unpublished messages in order and stops at the first failure.
type memoryOutbox struct {
	mu        sync.Mutex
	pending   []OutboxMessage
	published []OutboxMessage
}

func (m *memoryOutbox) PublishPending(ctx context.Context, limit int, publish func(context.Context, OutboxMessage) error) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	count := 0
	for len(m.pending) > 0 && count < limit {
		if err := publish(ctx, m.pending[0]); err != nil {
			return count, err
		}
		m.published = append(m.published, m.pending[0])
		m.pending = m.pending[1:]
		count++
	}
	return count, nil
}

func (m *memoryOutbox) counts() (pending, published int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.pending), len(m.published)
}

// flakyPublisher fails while down is true.
type flakyPublisher struct {
	mu   sync.Mutex
	down bool
}

func (p *flakyPublisher) Publish(context.Context, OutboxMessage) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.down {
		return errors.New("nats: no servers available")
	}
	return nil
}

func (p *flakyPublisher) setDown(down bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.down = down
}

func messages(n int) []OutboxMessage {
	out := make([]OutboxMessage, n)
	for i := range out {
		out[i] = OutboxMessage{ID: uuid.New(), Subject: "sales.completed", Payload: []byte("{}")}
	}
	return out
}

// startRelay runs a relay with a short interval until the test ends.
func startRelay(t *testing.T, outbox Outbox, publisher Publisher, batchSize int) {
	t.Helper()
	relay := NewRelay(outbox, publisher, slog.New(slog.NewTextHandler(io.Discard, nil)))
	relay.Interval = 5 * time.Millisecond
	relay.BatchSize = batchSize
	ctx, cancel := context.WithCancel(context.Background())
	var done sync.WaitGroup
	done.Go(func() { relay.Run(ctx) })
	t.Cleanup(func() {
		cancel()
		done.Wait()
	})
}

func waitUntil(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestRelayPublishesEverythingInBatches(t *testing.T) {
	outbox := &memoryOutbox{pending: messages(25)}
	startRelay(t, outbox, &flakyPublisher{}, 10)
	waitUntil(t, func() bool { _, published := outbox.counts(); return published == 25 })
}

// While NATS is down the events stay in the outbox; once it's back, they go
// out, in order.
func TestRelayCatchesUpAfterNATSComesBack(t *testing.T) {
	outbox := &memoryOutbox{pending: messages(3)}
	want := append([]OutboxMessage(nil), outbox.pending...)
	publisher := &flakyPublisher{down: true}
	startRelay(t, outbox, publisher, 10)

	time.Sleep(30 * time.Millisecond)
	if pending, _ := outbox.counts(); pending != 3 {
		t.Fatalf("%d pending while NATS is down, want 3", pending)
	}
	publisher.setDown(false)
	waitUntil(t, func() bool { _, published := outbox.counts(); return published == 3 })
	outbox.mu.Lock()
	defer outbox.mu.Unlock()
	for i, message := range outbox.published {
		if message.ID != want[i].ID {
			t.Errorf("published[%d] is out of order", i)
		}
	}
}
