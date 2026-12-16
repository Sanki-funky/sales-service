package usecase

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Sanki-funky/sales-service/internal/domain"
	"github.com/Sanki-funky/sales-service/internal/tenant"
)

// fakeSaleRepo records calls instead of using a database.
type fakeSaleRepo struct {
	created  []domain.Sale
	events   []domain.SaleCompleted
	gotLimit int
	err      error
}

func (f *fakeSaleRepo) Create(_ context.Context, sale domain.Sale, event domain.SaleCompleted) error {
	if f.err != nil {
		return f.err
	}
	f.created = append(f.created, sale)
	f.events = append(f.events, event)
	return nil
}

func (f *fakeSaleRepo) List(_ context.Context, _, _ uuid.UUID, limit int) ([]domain.Sale, error) {
	f.gotLimit = limit
	return nil, f.err
}

// fakeCatalog answers from a map and counts its calls.
type fakeCatalog struct {
	products map[uuid.UUID]ProductInfo
	err      error
	calls    int
}

func (f *fakeCatalog) Products(_ context.Context, ids []uuid.UUID) (map[uuid.UUID]ProductInfo, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	found := map[uuid.UUID]ProductInfo{}
	for _, id := range ids {
		if info, ok := f.products[id]; ok {
			found[id] = info
		}
	}
	return found, nil
}

var (
	tenantA    = uuid.MustParse("0193f3c2-1111-7000-8000-00000000000a")
	locationA  = uuid.MustParse("0193f3c2-5555-7000-8000-000000000001")
	cappuccino = uuid.MustParse("0193f3c2-3333-7000-8000-000000000001")
	saleID     = uuid.MustParse("0193f3c2-6666-7000-8000-000000000001")
	eventID    = uuid.MustParse("0193f3c2-7777-7000-8000-000000000001")
)

func newTestSales(repo *fakeSaleRepo, catalog *fakeCatalog) *Sales {
	s := NewSales(repo, catalog)
	ids := []uuid.UUID{saleID, eventID}
	s.newID = func() (uuid.UUID, error) {
		id := ids[0]
		ids = ids[1:]
		return id, nil
	}
	s.now = func() time.Time { return time.Date(2026, 12, 15, 11, 30, 0, 123456789, time.FixedZone("CET", 3600)) }
	return s
}

func menu() *fakeCatalog {
	return &fakeCatalog{products: map[uuid.UUID]ProductInfo{cappuccino: {PriceCents: 350, RecipeVersion: 1}}}
}

func TestCreateSaleCopiesPriceAndRecipeVersionFromCatalog(t *testing.T) {
	repo := &fakeSaleRepo{}
	ctx := tenant.WithID(context.Background(), tenantA)

	got, err := newTestSales(repo, menu()).Create(ctx, CreateSale{
		LocationID: locationA,
		Items:      []domain.Item{{ProductID: cappuccino, Quantity: 2}},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := domain.SaleLine{ProductID: cappuccino, Quantity: 2, UnitPriceCents: 350, RecipeVersion: 1}
	if got.ID != saleID || got.TenantID != tenantA || got.LocationID != locationA ||
		len(got.Lines) != 1 || got.Lines[0] != want ||
		!got.CreatedAt.Equal(time.Date(2026, 12, 15, 10, 30, 0, 123456000, time.UTC)) {
		t.Errorf("sale = %+v", got)
	}
	if len(repo.created) != 1 || len(repo.events) != 1 {
		t.Fatalf("saved %d sales and %d events, want 1 and 1", len(repo.created), len(repo.events))
	}
	event := repo.events[0]
	if event.EventID != eventID || event.SaleID != saleID || !event.OccurredAt.Equal(got.CreatedAt) {
		t.Errorf("event = %+v", event)
	}
}

func TestCreateSaleChecksTheInputBeforeAskingCatalog(t *testing.T) {
	ctx := tenant.WithID(context.Background(), tenantA)
	for name, input := range map[string]CreateSale{
		"no location":   {Items: []domain.Item{{ProductID: cappuccino, Quantity: 1}}},
		"no items":      {LocationID: locationA},
		"zero quantity": {LocationID: locationA, Items: []domain.Item{{ProductID: cappuccino, Quantity: 0}}},
	} {
		t.Run(name, func(t *testing.T) {
			catalog := menu()
			_, err := newTestSales(&fakeSaleRepo{}, catalog).Create(ctx, input)
			var invalid *domain.ValidationError
			if !errors.As(err, &invalid) {
				t.Fatalf("err = %v, want a ValidationError", err)
			}
			if catalog.calls != 0 {
				t.Error("catalog was asked about an invalid sale")
			}
		})
	}
}

func TestCreateSaleRejectsAProductCatalogDoesntKnow(t *testing.T) {
	repo := &fakeSaleRepo{}
	ctx := tenant.WithID(context.Background(), tenantA)
	unknown := uuid.New()
	_, err := newTestSales(repo, menu()).Create(ctx, CreateSale{
		LocationID: locationA,
		Items:      []domain.Item{{ProductID: cappuccino, Quantity: 1}, {ProductID: unknown, Quantity: 1}},
	})
	var invalid *domain.ValidationError
	if !errors.As(err, &invalid) || invalid.Field != "lines[1].productId" {
		t.Fatalf("err = %v, want a ValidationError for lines[1].productId", err)
	}
	if len(repo.created) != 0 {
		t.Error("the sale was saved")
	}
}

func TestCreateSaleWhileCatalogIsDown(t *testing.T) {
	repo := &fakeSaleRepo{}
	catalog := &fakeCatalog{err: fmt.Errorf("%w: timeout", ErrCatalogUnavailable)}
	ctx := tenant.WithID(context.Background(), tenantA)
	_, err := newTestSales(repo, catalog).Create(ctx, CreateSale{
		LocationID: locationA,
		Items:      []domain.Item{{ProductID: cappuccino, Quantity: 1}},
	})
	if !errors.Is(err, ErrCatalogUnavailable) {
		t.Fatalf("err = %v, want ErrCatalogUnavailable", err)
	}
	if len(repo.created) != 0 {
		t.Error("the sale was saved")
	}
}

func TestSalesNeedATenant(t *testing.T) {
	sales := newTestSales(&fakeSaleRepo{}, menu())
	if _, err := sales.Create(context.Background(), CreateSale{}); !errors.Is(err, tenant.ErrMissing) {
		t.Errorf("Create: err = %v, want tenant.ErrMissing", err)
	}
	if _, err := sales.List(context.Background(), ListSales{}); !errors.Is(err, tenant.ErrMissing) {
		t.Errorf("List: err = %v, want tenant.ErrMissing", err)
	}
}

func TestListSalesLimit(t *testing.T) {
	ctx := tenant.WithID(context.Background(), tenantA)
	tests := []struct {
		limit     int
		wantLimit int
		wantErr   bool
	}{
		{0, DefaultListLimit, false},
		{1, 1, false},
		{MaxListLimit, MaxListLimit, false},
		{-1, 0, true},
		{MaxListLimit + 1, 0, true},
	}
	for _, test := range tests {
		repo := &fakeSaleRepo{}
		_, err := newTestSales(repo, menu()).List(ctx, ListSales{Limit: test.limit})
		if (err != nil) != test.wantErr || repo.gotLimit != test.wantLimit {
			t.Errorf("limit %d: err = %v, repository got %d; want error %v and %d",
				test.limit, err, repo.gotLimit, test.wantErr, test.wantLimit)
		}
	}
}
