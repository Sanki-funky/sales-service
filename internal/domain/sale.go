package domain

import (
	"fmt"
	"time"

	"github.com/google/uuid"
)

const (
	MaxSaleLines  = 50
	MaxQuantity   = 1000
	MaxPriceCents = 1_000_000
)

// Item is what the till asks to sell: a product and how many. The use case
// checks the items with CheckItems, asks catalog for each product's price and
// recipe version, and then builds the Sale from the result.
type Item struct {
	ProductID uuid.UUID
	Quantity  int
}

// Sale is one sale at the till, at one location of one tenant. A sale
// never changes once it's recorded: a cancellation will be a separate
// record, not an edit.
type Sale struct {
	ID         uuid.UUID
	TenantID   uuid.UUID
	LocationID uuid.UUID
	Lines      []SaleLine
	CreatedAt  time.Time
}

// SaleLine is one product of a sale. The price and recipe version are copied
// from catalog when the sale is made, so later menu or recipe changes don't
// change what this sale cost or which ingredients it used.
type SaleLine struct {
	ProductID      uuid.UUID
	Quantity       int
	UnitPriceCents int
	RecipeVersion  int
}

// TotalCents is the sum of quantity × unit price over all lines. With the
// limits above it is at most 5·10¹⁰, well inside an int64.
func (s Sale) TotalCents() int {
	total := 0
	for _, line := range s.Lines {
		total += line.Quantity * line.UnitPriceCents
	}
	return total
}

// CheckItems checks what the till asks to sell, before anyone asks catalog
// about the products: there is at least one item and at most MaxSaleLines,
// each product appears once, and each quantity is from 1 to MaxQuantity.
func CheckItems(items []Item) error {
	switch {
	case len(items) == 0:
		return &ValidationError{Field: "lines", Message: "must contain at least one product"}
	case len(items) > MaxSaleLines:
		return &ValidationError{Field: "lines", Message: fmt.Sprintf("must contain at most %d products", MaxSaleLines)}
	}
	seen := make(map[uuid.UUID]bool, len(items))
	for i, item := range items {
		switch {
		case item.ProductID == uuid.Nil:
			return &ValidationError{Field: fmt.Sprintf("lines[%d].productId", i), Message: "is required"}
		case seen[item.ProductID]:
			return &ValidationError{Field: fmt.Sprintf("lines[%d].productId", i), Message: "appears more than once"}
		case item.Quantity <= 0:
			return &ValidationError{Field: fmt.Sprintf("lines[%d].quantity", i), Message: "must be greater than 0"}
		case item.Quantity > MaxQuantity:
			return &ValidationError{Field: fmt.Sprintf("lines[%d].quantity", i), Message: fmt.Sprintf("must be at most %d", MaxQuantity)}
		}
		seen[item.ProductID] = true
	}
	return nil
}

// NewSale checks the input and builds a sale. The lines keep their order.
// Besides the CheckItems rules, every line needs the price and recipe
// version that catalog reported.
func NewSale(id, tenantID, locationID uuid.UUID, lines []SaleLine, createdAt time.Time) (Sale, error) {
	if locationID == uuid.Nil {
		return Sale{}, &ValidationError{Field: "locationId", Message: "is required"}
	}
	items := make([]Item, len(lines))
	for i, line := range lines {
		items[i] = Item{ProductID: line.ProductID, Quantity: line.Quantity}
	}
	if err := CheckItems(items); err != nil {
		return Sale{}, err
	}
	for i, line := range lines {
		switch {
		case line.UnitPriceCents < 0 || line.UnitPriceCents > MaxPriceCents:
			return Sale{}, &ValidationError{Field: fmt.Sprintf("lines[%d].unitPriceCents", i), Message: fmt.Sprintf("must be from 0 to %d", MaxPriceCents)}
		case line.RecipeVersion < 1:
			return Sale{}, &ValidationError{Field: fmt.Sprintf("lines[%d].recipeVersion", i), Message: "must be at least 1"}
		}
	}
	return Sale{
		ID:         id,
		TenantID:   tenantID,
		LocationID: locationID,
		Lines:      append([]SaleLine(nil), lines...),
		CreatedAt:  createdAt,
	}, nil
}

// UnknownProductError is the validation error for a line whose product
// catalog doesn't know, or which has no recipe yet, so it can't be sold.
func UnknownProductError(index int) *ValidationError {
	return &ValidationError{Field: fmt.Sprintf("lines[%d].productId", index), Message: "no such product, or it has no recipe yet"}
}
