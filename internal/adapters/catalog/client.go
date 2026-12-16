// Package catalog is the REST client for catalog-service. It implements
// usecase.Catalog: for each product of a sale it asks catalog for the current
// price and recipe version.
package catalog

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/google/uuid"

	"github.com/Sanki-funky/sales-service/internal/tenant"
	"github.com/Sanki-funky/sales-service/internal/usecase"
)

// tenantHeader carries the tenant to catalog, the same header the till sends
// to sales. Once Keycloak is in place, sales will pass on the access token
// instead.
const tenantHeader = "X-Tenant-ID"

// maxBodyBytes limits how much of a response the client reads. A menu is far
// smaller; the limit protects sales from a broken or hostile response.
const maxBodyBytes = 4 << 20

// Client asks catalog-service about products over HTTP.
type Client struct {
	baseURL string
	timeout time.Duration
	http    *http.Client
}

// Client implements usecase.Catalog. The compiler checks this line.
var _ usecase.Catalog = (*Client)(nil)

// NewClient returns a client for the catalog at baseURL, such as
// http://catalog:8080. timeout limits one whole lookup, however many calls
// it takes, so the till never waits longer than that for catalog.
func NewClient(baseURL string, timeout time.Duration) *Client {
	return &Client{baseURL: baseURL, timeout: timeout, http: &http.Client{}}
}

// Products returns the price and latest recipe version of each product in ids
// that the context's tenant has and that has a recipe. Unknown products and
// products without a recipe are left out of the map.
//
// It makes 1 + n calls: GET /products for the prices, then
// GET /products/{id}/recipe for each requested product that exists.
// Catalog has no single call that returns both yet; a gRPC call will
// replace this with one round trip.
func (c *Client) Products(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]usecase.ProductInfo, error) {
	tenantID, err := tenant.FromContext(ctx)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	prices, err := c.prices(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	found := make(map[uuid.UUID]usecase.ProductInfo, len(ids))
	for _, id := range ids {
		price, exists := prices[id]
		if !exists {
			continue // not on this tenant's menu: no need to ask for a recipe
		}
		version, hasRecipe, err := c.recipeVersion(ctx, tenantID, id)
		if err != nil {
			return nil, err
		}
		if hasRecipe {
			found[id] = usecase.ProductInfo{PriceCents: price, RecipeVersion: version}
		}
	}
	return found, nil
}

// prices calls GET /products and returns each product's price in cents.
func (c *Client) prices(ctx context.Context, tenantID uuid.UUID) (map[uuid.UUID]int, error) {
	// Only the fields sales needs. Catalog sends more (name, createdAt); the
	// decoder ignores them, so a new field in catalog doesn't break sales.
	var body struct {
		Items []struct {
			ID         uuid.UUID `json:"id"`
			PriceCents int       `json:"priceCents"`
		} `json:"items"`
	}
	status, err := c.getJSON(ctx, tenantID, &body, "products")
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, unexpectedStatus("GET /products", status)
	}
	prices := make(map[uuid.UUID]int, len(body.Items))
	for _, item := range body.Items {
		prices[item.ID] = item.PriceCents
	}
	return prices, nil
}

// recipeVersion calls GET /products/{id}/recipe and returns the latest
// version. hasRecipe is false when catalog answers 404: the product has no
// recipe yet (or doesn't exist), so it can't be sold. That's an answer, not
// an error.
func (c *Client) recipeVersion(ctx context.Context, tenantID, productID uuid.UUID) (version int, hasRecipe bool, err error) {
	var body struct {
		Version int `json:"version"`
	}
	status, err := c.getJSON(ctx, tenantID, &body, "products", productID.String(), "recipe")
	switch {
	case err != nil:
		return 0, false, err
	case status == http.StatusNotFound:
		return 0, false, nil
	case status != http.StatusOK:
		return 0, false, unexpectedStatus("GET /products/{id}/recipe", status)
	case body.Version < 1:
		return 0, false, fmt.Errorf("catalog: recipe of %s has version %d", productID, body.Version)
	}
	return body.Version, true, nil
}

// getJSON sends GET baseURL/path... as the tenant and returns the status
// code. Only a 200 response is decoded into dst; for any other status the
// caller decides what it means.
//
// When catalog can't be reached at all (connection refused, DNS, timeout),
// or its 200 response isn't the JSON we expect, the error wraps
// usecase.ErrCatalogUnavailable.
func (c *Client) getJSON(ctx context.Context, tenantID uuid.UUID, dst any, path ...string) (int, error) {
	// JoinPath handles the slashes, so CATALOG_URL may end with / or not.
	u, err := url.JoinPath(c.baseURL, path...)
	if err != nil {
		return 0, fmt.Errorf("catalog URL: %w", err)
	}
	// WithContext: when the sale's request is cancelled or the timeout
	// passes, this call stops too.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return 0, fmt.Errorf("catalog request: %w", err)
	}
	req.Header.Set(tenantHeader, tenantID.String())
	req.Header.Set("Accept", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return 0, fmt.Errorf("%w: %w", usecase.ErrCatalogUnavailable, err)
	}
	// Always close the body, or the connection is never reused and sales
	// eventually runs out of them.
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		// Read the rest, so the connection can be reused for the next call.
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxBodyBytes))
		return resp.StatusCode, nil
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBodyBytes)).Decode(dst); err != nil {
		return 0, fmt.Errorf("%w: decode GET %s: %w", usecase.ErrCatalogUnavailable, u, err)
	}
	return resp.StatusCode, nil
}

// unexpectedStatus is the error for a status the client doesn't expect.
// 5xx means catalog has a problem: the sale gets 503 and can be retried.
// Anything else (such as 400) means sales sent something catalog doesn't
// accept, which is a bug in sales: the sale gets 500 and it's logged.
func unexpectedStatus(call string, status int) error {
	if status >= 500 {
		return fmt.Errorf("%w: %s answered %d", usecase.ErrCatalogUnavailable, call, status)
	}
	return fmt.Errorf("catalog: %s answered %d", call, status)
}
