package postgres

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Sanki-funky/sales-service/internal/usecase"
)

// OutboxRepository implements usecase.Outbox. Unlike the other repositories
// it works across all tenants: the relay publishes every tenant's events.
type OutboxRepository struct {
	pool *pgxpool.Pool
}

func NewOutboxRepository(pool *pgxpool.Pool) *OutboxRepository {
	return &OutboxRepository{pool: pool}
}

// PublishPending locks up to limit unpublished messages, oldest first, passes
// them to publish one by one, and marks the accepted ones as published. It
// stops at the first failure and keeps the marks made so far.
//
// FOR UPDATE SKIP LOCKED lets several pods run the relay: each takes rows the
// others haven't locked, so they don't send the same message at the same
// time. If a pod crashes after publishing but before committing, its rows are
// sent again later; the Nats-Msg-Id header and the consumers' eventId check
// make that harmless.
func (r *OutboxRepository) PublishPending(ctx context.Context, limit int, publish func(context.Context, usecase.OutboxMessage) error) (int, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("begin: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // a no-op after Commit

	rows, err := tx.Query(ctx,
		`SELECT id, subject, payload
		 FROM outbox
		 WHERE published_at IS NULL
		 ORDER BY created_at, id
		 LIMIT $1
		 FOR UPDATE SKIP LOCKED`,
		limit)
	if err != nil {
		return 0, fmt.Errorf("read outbox: %w", err)
	}
	messages, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (usecase.OutboxMessage, error) {
		var message usecase.OutboxMessage
		err := row.Scan(&message.ID, &message.Subject, &message.Payload)
		return message, err
	})
	if err != nil {
		return 0, fmt.Errorf("read outbox: %w", err)
	}

	published := make([]uuid.UUID, 0, len(messages))
	var publishErr error
	for _, message := range messages {
		if publishErr = publish(ctx, message); publishErr != nil {
			publishErr = fmt.Errorf("publish %s: %w", message.ID, publishErr)
			break
		}
		published = append(published, message.ID)
	}

	if len(published) > 0 {
		// The context may be cancelled by now (shutdown); still record what
		// was sent, so it isn't sent again.
		ctx := context.WithoutCancel(ctx)
		_, err = tx.Exec(ctx, `UPDATE outbox SET published_at = now() WHERE id = ANY($1)`, published)
		if err != nil {
			return 0, fmt.Errorf("mark published: %w", err)
		}
		if err := tx.Commit(ctx); err != nil {
			return 0, fmt.Errorf("commit: %w", err)
		}
	}
	return len(published), publishErr
}
