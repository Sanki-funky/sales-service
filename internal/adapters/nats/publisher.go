// Package nats is the NATS JetStream adapter: the connection and the
// publisher the outbox relay sends events with.
package nats

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/Sanki-funky/sales-service/internal/usecase"
)

// The stream that stores sales' events. Consumers such as inventory read
// from it with their own durable consumer.
const (
	StreamName     = "SALES"
	StreamSubjects = "sales.>"
)

// Connect connects to NATS. Like the database pool, it doesn't wait for the
// server: if NATS is down, it keeps trying in the background, and the
// service still starts and records sales. Their events wait in the outbox.
func Connect(url string, logger *slog.Logger) (*nats.Conn, error) {
	return nats.Connect(url,
		nats.Name("sales-service"),
		nats.RetryOnFailedConnect(true),
		nats.MaxReconnects(-1),
		nats.ReconnectWait(2*time.Second),
		nats.ConnectHandler(func(*nats.Conn) { logger.Info("connected to NATS") }),
		nats.ReconnectHandler(func(*nats.Conn) { logger.Info("reconnected to NATS") }),
		nats.DisconnectErrHandler(func(_ *nats.Conn, err error) {
			if err != nil {
				logger.Warn("disconnected from NATS", slog.Any("error", err))
			}
		}),
	)
}

// Publisher implements usecase.Publisher with JetStream.
type Publisher struct {
	js jetstream.JetStream

	mu          sync.Mutex
	streamReady bool
}

func NewPublisher(nc *nats.Conn) (*Publisher, error) {
	js, err := jetstream.New(nc)
	if err != nil {
		return nil, fmt.Errorf("jetstream: %w", err)
	}
	return &Publisher{js: js}, nil
}

// Publish sends one message and waits for JetStream's acknowledgement, which
// means the message is stored in the stream. The Nats-Msg-Id header is the
// event id: if the relay sends the same event twice within the stream's
// duplicate window (2 minutes by default), JetStream keeps only one.
func (p *Publisher) Publish(ctx context.Context, message usecase.OutboxMessage) error {
	if err := p.ensureStream(ctx); err != nil {
		return err
	}
	msg := nats.NewMsg(message.Subject)
	msg.Data = message.Payload
	msg.Header.Set("Content-Type", "application/json")
	_, err := p.js.PublishMsg(ctx, msg, jetstream.WithMsgID(message.ID.String()))
	return err
}

// ensureStream creates the SALES stream if it doesn't exist yet. It runs on
// the first publish rather than at startup, so the service starts while NATS
// is down. An existing stream is left as it is, so settings changed on the
// server aren't overwritten.
func (p *Publisher) ensureStream(ctx context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.streamReady {
		return nil
	}
	_, err := p.js.Stream(ctx, StreamName)
	if errors.Is(err, jetstream.ErrStreamNotFound) {
		_, err = p.js.CreateStream(ctx, jetstream.StreamConfig{
			Name:     StreamName,
			Subjects: []string{StreamSubjects},
			Storage:  jetstream.FileStorage,
			// Keep events for a while, so a consumer that was down for a
			// few days, or a new one, can still read them.
			MaxAge: 30 * 24 * time.Hour,
		})
	}
	if err != nil {
		return fmt.Errorf("stream %s: %w", StreamName, err)
	}
	p.streamReady = true
	return nil
}
