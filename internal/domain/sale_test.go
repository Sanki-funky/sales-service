package domain

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestNewSaleKeepsTheLinesInOrder(t *testing.T) {
	cappuccino, croissant := uuid.New(), uuid.New()
	lines := []SaleLine{
		{ProductID: cappuccino, Quantity: 2, UnitPriceCents: 350, RecipeVersion: 1},
		{ProductID: croissant, Quantity: 1, UnitPriceCents: 220, RecipeVersion: 3},
	}
	sale, err := NewSale(uuid.New(), uuid.New(), uuid.New(), lines, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(sale.Lines, lines) {
		t.Errorf("lines = %+v, want %+v", sale.Lines, lines)
	}
	// The sale has its own copy: changing the caller's slice doesn't change it.
	lines[0].Quantity = 99
	if sale.Lines[0].Quantity != 2 {
		t.Error("the sale shares its lines with the caller")
	}
}

func TestTotalCents(t *testing.T) {
	sale := Sale{Lines: []SaleLine{
		{Quantity: 2, UnitPriceCents: 350},
		{Quantity: 1, UnitPriceCents: 220},
		{Quantity: 3, UnitPriceCents: 0},
	}}
	if got := sale.TotalCents(); got != 920 {
		t.Errorf("TotalCents = %d, want 920", got)
	}
}

func TestCheckItemsRejectsInvalidItems(t *testing.T) {
	cappuccino := uuid.New()
	tooMany := make([]Item, MaxSaleLines+1)
	for i := range tooMany {
		tooMany[i] = Item{ProductID: uuid.New(), Quantity: 1}
	}
	tests := []struct {
		name      string
		items     []Item
		wantField string
	}{
		{"no items", nil, "lines"},
		{"too many items", tooMany, "lines"},
		{"missing product", []Item{{Quantity: 1}}, "lines[0].productId"},
		{"product twice", []Item{{ProductID: cappuccino, Quantity: 1}, {ProductID: cappuccino, Quantity: 2}}, "lines[1].productId"},
		{"zero quantity", []Item{{ProductID: cappuccino, Quantity: 0}}, "lines[0].quantity"},
		{"negative quantity", []Item{{ProductID: cappuccino, Quantity: -1}}, "lines[0].quantity"},
		{"quantity too large", []Item{{ProductID: cappuccino, Quantity: MaxQuantity + 1}}, "lines[0].quantity"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assertField(t, CheckItems(test.items), test.wantField)
		})
	}
}

func TestCheckItemsAcceptsTheLimits(t *testing.T) {
	items := make([]Item, MaxSaleLines)
	for i := range items {
		items[i] = Item{ProductID: uuid.New(), Quantity: MaxQuantity}
	}
	if err := CheckItems(items); err != nil {
		t.Fatal(err)
	}
}

func TestNewSaleRejectsInvalidInput(t *testing.T) {
	valid := SaleLine{ProductID: uuid.New(), Quantity: 1, UnitPriceCents: 350, RecipeVersion: 1}
	with := func(change func(*SaleLine)) []SaleLine {
		line := valid
		change(&line)
		return []SaleLine{line}
	}
	tests := []struct {
		name       string
		locationID uuid.UUID
		lines      []SaleLine
		wantField  string
	}{
		{"missing location", uuid.Nil, []SaleLine{valid}, "locationId"},
		{"no lines", uuid.New(), nil, "lines"},
		{"zero quantity", uuid.New(), with(func(l *SaleLine) { l.Quantity = 0 }), "lines[0].quantity"},
		{"negative price", uuid.New(), with(func(l *SaleLine) { l.UnitPriceCents = -1 }), "lines[0].unitPriceCents"},
		{"price too large", uuid.New(), with(func(l *SaleLine) { l.UnitPriceCents = MaxPriceCents + 1 }), "lines[0].unitPriceCents"},
		{"no recipe version", uuid.New(), with(func(l *SaleLine) { l.RecipeVersion = 0 }), "lines[0].recipeVersion"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := NewSale(uuid.New(), uuid.New(), test.locationID, test.lines, time.Now())
			assertField(t, err, test.wantField)
		})
	}
}

func TestNewSaleCompletedDescribesTheSale(t *testing.T) {
	sale, err := NewSale(uuid.New(), uuid.New(), uuid.New(),
		[]SaleLine{{ProductID: uuid.New(), Quantity: 2, UnitPriceCents: 350, RecipeVersion: 1}},
		time.Date(2026, 12, 15, 10, 30, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	eventID := uuid.New()
	event := NewSaleCompleted(eventID, sale)
	if event.EventID != eventID || event.SaleID != sale.ID || event.TenantID != sale.TenantID ||
		event.LocationID != sale.LocationID || !event.OccurredAt.Equal(sale.CreatedAt) ||
		!slices.Equal(event.Lines, sale.Lines) {
		t.Errorf("event = %+v, doesn't match sale %+v", event, sale)
	}
}

func assertField(t *testing.T, err error, wantField string) {
	t.Helper()
	var invalid *ValidationError
	if !errors.As(err, &invalid) {
		t.Fatalf("err = %v, want a ValidationError", err)
	}
	if invalid.Field != wantField {
		t.Errorf("field = %q, want %q", invalid.Field, wantField)
	}
}
