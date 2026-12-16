package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Sanki-funky/sales-service/internal/domain"
	"github.com/Sanki-funky/sales-service/internal/usecase"
	"github.com/Sanki-funky/sales-service/migrations"
)

// newMigratedPool is an empty, migrated database for one test.
func newMigratedPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	databaseURL := newTestDatabase(t)
	ctx := context.Background()
	if err := Migrate(ctx, databaseURL, migrations.FS, discardLogger()); err != nil {
		t.Fatal(err)
	}
	pool, err := Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// newSale builds a sale of 2 cappuccinos and 1 croissant, createdAt minutes
// after a fixed time.
func newSale(t *testing.T, tenantID, locationID uuid.UUID, minutes int) (domain.Sale, domain.SaleCompleted) {
	t.Helper()
	id, err := uuid.NewV7()
	if err != nil {
		t.Fatal(err)
	}
	sale, err := domain.NewSale(id, tenantID, locationID, []domain.SaleLine{
		{ProductID: uuid.New(), Quantity: 2, UnitPriceCents: 350, RecipeVersion: 1},
		{ProductID: uuid.New(), Quantity: 1, UnitPriceCents: 220, RecipeVersion: 3},
	}, time.Date(2026, 12, 15, 10, minutes, 0, 123456000, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	return sale, domain.NewSaleCompleted(uuid.New(), sale)
}

func TestCreateAndListSales(t *testing.T) {
	pool := newMigratedPool(t)
	repo := NewSaleRepository(pool)
	ctx := context.Background()
	tenantA, tenantB := uuid.New(), uuid.New()
	locationA, locationB := uuid.New(), uuid.New()

	var created []domain.Sale
	for i, location := range []uuid.UUID{locationA, locationB, locationA} {
		sale, event := newSale(t, tenantA, location, i)
		if err := repo.Create(ctx, sale, event); err != nil {
			t.Fatal(err)
		}
		created = append(created, sale)
	}
	other, otherEvent := newSale(t, tenantB, locationA, 9)
	if err := repo.Create(ctx, other, otherEvent); err != nil {
		t.Fatal(err)
	}

	all, err := repo.List(ctx, tenantA, uuid.Nil, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 3 {
		t.Fatalf("got %d sales, want tenant A's 3", len(all))
	}
	for i, sale := range all {
		want := created[2-i] // newest first
		if sale.ID != want.ID || sale.LocationID != want.LocationID || !sale.CreatedAt.Equal(want.CreatedAt) ||
			!slices.Equal(sale.Lines, want.Lines) {
			t.Errorf("sale %d = %+v, want %+v", i, sale, want)
		}
	}

	atA, err := repo.List(ctx, tenantA, locationA, 10)
	if err != nil || len(atA) != 2 {
		t.Errorf("at location A: %d sales, err %v; want 2", len(atA), err)
	}
	limited, err := repo.List(ctx, tenantA, uuid.Nil, 1)
	if err != nil || len(limited) != 1 || limited[0].ID != created[2].ID {
		t.Errorf("limit 1: %+v, err %v; want only the newest sale", limited, err)
	}
}

func TestCreateSaleWritesItsEventToTheOutbox(t *testing.T) {
	pool := newMigratedPool(t)
	ctx := context.Background()
	sale, event := newSale(t, uuid.New(), uuid.New(), 0)
	if err := NewSaleRepository(pool).Create(ctx, sale, event); err != nil {
		t.Fatal(err)
	}

	var got []usecase.OutboxMessage
	count, err := NewOutboxRepository(pool).PublishPending(ctx, 10, func(_ context.Context, message usecase.OutboxMessage) error {
		got = append(got, message)
		return nil
	})
	if err != nil || count != 1 || len(got) != 1 {
		t.Fatalf("published %d (%d messages), err %v; want 1", count, len(got), err)
	}
	if got[0].ID != event.EventID || got[0].Subject != "sales.completed" {
		t.Errorf("message = %+v", got[0])
	}
	var payload struct {
		SaleID uuid.UUID `json:"saleId"`
	}
	if err := json.Unmarshal(got[0].Payload, &payload); err != nil || payload.SaleID != sale.ID {
		t.Errorf("payload %s: saleId %v, err %v; want %v", got[0].Payload, payload.SaleID, err, sale.ID)
	}
}

// A sale whose transaction fails leaves neither the sale nor its event.
func TestFailedCreateLeavesNothing(t *testing.T) {
	pool := newMigratedPool(t)
	repo := NewSaleRepository(pool)
	ctx := context.Background()
	sale, event := newSale(t, uuid.New(), uuid.New(), 0)
	if err := repo.Create(ctx, sale, event); err != nil {
		t.Fatal(err)
	}
	// The same event id again: the outbox insert, the last step, fails.
	again, _ := newSale(t, sale.TenantID, sale.LocationID, 1)
	if err := repo.Create(ctx, again, domain.NewSaleCompleted(event.EventID, again)); err == nil {
		t.Fatal("expected a duplicate key error")
	}
	sales, err := repo.List(ctx, sale.TenantID, uuid.Nil, 10)
	if err != nil || len(sales) != 1 {
		t.Errorf("%d sales, err %v; want only the first one", len(sales), err)
	}
}

func TestPublishPendingStopsAtTheFirstFailure(t *testing.T) {
	pool := newMigratedPool(t)
	repo := NewSaleRepository(pool)
	outbox := NewOutboxRepository(pool)
	ctx := context.Background()
	var events []domain.SaleCompleted
	for i := range 3 {
		sale, event := newSale(t, uuid.New(), uuid.New(), i)
		if err := repo.Create(ctx, sale, event); err != nil {
			t.Fatal(err)
		}
		events = append(events, event)
	}

	// The second message fails: only the first is marked.
	calls := 0
	count, err := outbox.PublishPending(ctx, 10, func(context.Context, usecase.OutboxMessage) error {
		calls++
		if calls == 2 {
			return errors.New("nats down")
		}
		return nil
	})
	if err == nil || count != 1 {
		t.Fatalf("count %d, err %v; want 1 and an error", count, err)
	}

	// Next time, the other two come, in order.
	var ids []uuid.UUID
	count, err = outbox.PublishPending(ctx, 10, func(_ context.Context, message usecase.OutboxMessage) error {
		ids = append(ids, message.ID)
		return nil
	})
	if err != nil || count != 2 || !slices.Equal(ids, []uuid.UUID{events[1].EventID, events[2].EventID}) {
		t.Errorf("second run: %d, %v, err %v; want the 2nd and 3rd event", count, ids, err)
	}

	// And then nothing is left.
	count, err = outbox.PublishPending(ctx, 10, func(context.Context, usecase.OutboxMessage) error { return nil })
	if err != nil || count != 0 {
		t.Errorf("third run: %d, err %v; want 0", count, err)
	}
}
