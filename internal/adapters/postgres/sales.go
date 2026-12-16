package postgres

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Sanki-funky/sales-service/internal/adapters/events"
	"github.com/Sanki-funky/sales-service/internal/domain"
)

// SaleRepository implements usecase.SaleRepository. Every query filters by
// tenant_id.
type SaleRepository struct {
	pool *pgxpool.Pool
}

func NewSaleRepository(pool *pgxpool.Pool) *SaleRepository {
	return &SaleRepository{pool: pool}
}

// Create saves the sale, its lines and its sales.completed event in one
// transaction. This is the transactional outbox: if the service crashes at
// any point, either the sale and its event are both saved, or neither is.
// A sale can never be recorded without inventory hearing about it.
func (r *SaleRepository) Create(ctx context.Context, sale domain.Sale, event domain.SaleCompleted) error {
	payload, err := events.SaleCompleted(event)
	if err != nil {
		return fmt.Errorf("encode event: %w", err)
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // a no-op after Commit

	_, err = tx.Exec(ctx,
		`INSERT INTO sales (id, tenant_id, location_id, created_at) VALUES ($1, $2, $3, $4)`,
		sale.ID, sale.TenantID, sale.LocationID, sale.CreatedAt)
	if err != nil {
		return fmt.Errorf("insert sale: %w", err)
	}
	for i, line := range sale.Lines {
		_, err = tx.Exec(ctx,
			`INSERT INTO sale_lines (sale_id, tenant_id, line_no, product_id, quantity, unit_price_cents, recipe_version)
			 VALUES ($1, $2, $3, $4, $5, $6, $7)`,
			sale.ID, sale.TenantID, i, line.ProductID, line.Quantity, line.UnitPriceCents, line.RecipeVersion)
		if err != nil {
			return fmt.Errorf("insert sale line: %w", err)
		}
	}
	_, err = tx.Exec(ctx,
		`INSERT INTO outbox (id, tenant_id, subject, payload, created_at) VALUES ($1, $2, $3, $4, $5)`,
		event.EventID, sale.TenantID, domain.SaleCompletedSubject, payload, sale.CreatedAt)
	if err != nil {
		return fmt.Errorf("insert outbox event: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

// List returns the tenant's newest sales first, with their lines in the order
// they were sold. A zero locationID means every location.
func (r *SaleRepository) List(ctx context.Context, tenantID, locationID uuid.UUID, limit int) ([]domain.Sale, error) {
	// Two queries instead of one JOIN, so LIMIT counts sales, not lines.
	rows, err := r.pool.Query(ctx,
		`SELECT id, tenant_id, location_id, created_at
		 FROM sales
		 WHERE tenant_id = $1 AND ($2::uuid IS NULL OR location_id = $2)
		 ORDER BY created_at DESC, id DESC
		 LIMIT $3`,
		tenantID, nullable(locationID), limit)
	if err != nil {
		return nil, fmt.Errorf("list sales: %w", err)
	}
	sales, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.Sale, error) {
		var sale domain.Sale
		err := row.Scan(&sale.ID, &sale.TenantID, &sale.LocationID, &sale.CreatedAt)
		sale.CreatedAt = sale.CreatedAt.UTC()
		return sale, err
	})
	if err != nil {
		return nil, fmt.Errorf("list sales: %w", err)
	}
	if len(sales) == 0 {
		return sales, nil
	}

	ids := make([]uuid.UUID, len(sales))
	bySale := make(map[uuid.UUID]*domain.Sale, len(sales))
	for i := range sales {
		ids[i] = sales[i].ID
		bySale[sales[i].ID] = &sales[i]
	}
	rows, err = r.pool.Query(ctx,
		`SELECT sale_id, product_id, quantity, unit_price_cents, recipe_version
		 FROM sale_lines
		 WHERE tenant_id = $1 AND sale_id = ANY($2)
		 ORDER BY sale_id, line_no`,
		tenantID, ids)
	if err != nil {
		return nil, fmt.Errorf("list sale lines: %w", err)
	}
	var saleID uuid.UUID
	var line domain.SaleLine
	_, err = pgx.ForEachRow(rows, []any{&saleID, &line.ProductID, &line.Quantity, &line.UnitPriceCents, &line.RecipeVersion}, func() error {
		sale := bySale[saleID]
		sale.Lines = append(sale.Lines, line)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("list sale lines: %w", err)
	}
	return sales, nil
}

// nullable turns the zero UUID into SQL NULL, for optional filters.
func nullable(id uuid.UUID) *uuid.UUID {
	if id == uuid.Nil {
		return nil
	}
	return &id
}
