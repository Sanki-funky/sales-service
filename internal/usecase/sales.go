// Package usecase holds sales' operations: recording and listing sales, and
// relaying their events from the outbox to NATS. It depends on interfaces
// (repositories, catalog, publisher) that the adapters implement.
package usecase

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/Sanki-funky/sales-service/internal/domain"
	"github.com/Sanki-funky/sales-service/internal/tenant"
)

const (
	// DefaultListLimit is how many sales List returns when no limit is given.
	DefaultListLimit = 50
	// MaxListLimit is the most sales List returns at once.
	MaxListLimit = 100
)

// SaleRepository stores sales. Every method works inside one tenant. The
// PostgreSQL adapter implements it.
type SaleRepository interface {
	// Create saves the sale, its lines and its event in one transaction:
	// afterwards either all of them exist or none does. The event goes to the
	// outbox, from where the Relay publishes it.
	Create(ctx context.Context, sale domain.Sale, event domain.SaleCompleted) error
	// List returns the tenant's newest sales first, at most limit of them.
	// A zero locationID means every location.
	List(ctx context.Context, tenantID, locationID uuid.UUID, limit int) ([]domain.Sale, error)
}

// Sales is the record and list operations for sales.
type Sales struct {
	repo    SaleRepository
	catalog Catalog
	newID   func() (uuid.UUID, error)
	now     func() time.Time
}

func NewSales(repo SaleRepository, catalog Catalog) *Sales {
	return &Sales{repo: repo, catalog: catalog, newID: uuid.NewV7, now: time.Now}
}

// CreateSale is the input for Create: what the till asks to sell, and where.
type CreateSale struct {
	LocationID uuid.UUID
	Items      []domain.Item
}

// Create records a sale for the current tenant. It asks catalog for each
// product's current price and recipe version, and stores them with the sale.
//
// It returns a *domain.ValidationError when the input breaks a rule or a
// product can't be sold, and an error wrapping ErrCatalogUnavailable when
// catalog can't be asked.
func (s *Sales) Create(ctx context.Context, input CreateSale) (domain.Sale, error) {
	tenantID, err := tenant.FromContext(ctx)
	if err != nil {
		return domain.Sale{}, err
	}
	// Check the input first, so a bad request never reaches catalog.
	if input.LocationID == uuid.Nil {
		return domain.Sale{}, &domain.ValidationError{Field: "locationId", Message: "is required"}
	}
	if err := domain.CheckItems(input.Items); err != nil {
		return domain.Sale{}, err
	}

	ids := make([]uuid.UUID, len(input.Items))
	for i, item := range input.Items {
		ids[i] = item.ProductID
	}
	products, err := s.catalog.Products(ctx, ids)
	if err != nil {
		return domain.Sale{}, err
	}
	lines := make([]domain.SaleLine, len(input.Items))
	for i, item := range input.Items {
		product, ok := products[item.ProductID]
		if !ok {
			return domain.Sale{}, domain.UnknownProductError(i)
		}
		lines[i] = domain.SaleLine{
			ProductID:      item.ProductID,
			Quantity:       item.Quantity,
			UnitPriceCents: product.PriceCents,
			RecipeVersion:  product.RecipeVersion,
		}
	}

	saleID, err := s.newID()
	if err != nil {
		return domain.Sale{}, fmt.Errorf("generate sale id: %w", err)
	}
	eventID, err := s.newID()
	if err != nil {
		return domain.Sale{}, fmt.Errorf("generate event id: %w", err)
	}
	// Postgres stores microseconds, so drop the rest now: the returned sale
	// then equals what a later List reads back.
	createdAt := s.now().UTC().Truncate(time.Microsecond)

	sale, err := domain.NewSale(saleID, tenantID, input.LocationID, lines, createdAt)
	if err != nil {
		return domain.Sale{}, err
	}
	if err := s.repo.Create(ctx, sale, domain.NewSaleCompleted(eventID, sale)); err != nil {
		return domain.Sale{}, err
	}
	return sale, nil
}

// ListSales is the input for List.
type ListSales struct {
	// LocationID limits the list to one location; zero means all.
	LocationID uuid.UUID
	// Limit is how many sales to return, 1 to MaxListLimit; zero means
	// DefaultListLimit.
	Limit int
}

// List returns the current tenant's newest sales first.
func (s *Sales) List(ctx context.Context, input ListSales) ([]domain.Sale, error) {
	tenantID, err := tenant.FromContext(ctx)
	if err != nil {
		return nil, err
	}
	limit := input.Limit
	switch {
	case limit == 0:
		limit = DefaultListLimit
	case limit < 0 || limit > MaxListLimit:
		return nil, &domain.ValidationError{Field: "limit", Message: fmt.Sprintf("must be from 1 to %d", MaxListLimit)}
	}
	return s.repo.List(ctx, tenantID, input.LocationID, limit)
}
