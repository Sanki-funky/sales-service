package usecase

import (
	"context"
	"errors"

	"github.com/google/uuid"
)

// ProductInfo is what sales needs to know about a product to sell it.
type ProductInfo struct {
	// PriceCents is the menu price right now, in cents.
	PriceCents int
	// RecipeVersion is the product's latest recipe version right now.
	// Inventory deducts the ingredients of exactly this version.
	RecipeVersion int
}

// Catalog looks up products in catalog-service. It's an interface so the use
// case doesn't care whether the answer comes over REST or gRPC, and tests can
// pass a fake.
type Catalog interface {
	// Products returns the info of each product in ids that the context's
	// tenant has and that has a recipe. Products it doesn't know, or that
	// have no recipe yet, are missing from the map: that isn't an error.
	//
	// When catalog can't be asked (it's down, slow, or answers with an
	// error), the returned error wraps ErrCatalogUnavailable.
	Products(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]ProductInfo, error)
}

// ErrCatalogUnavailable means catalog couldn't be asked. The sale can't be
// priced, so it isn't recorded; the till can try again.
var ErrCatalogUnavailable = errors.New("the catalog is unavailable; try again")
