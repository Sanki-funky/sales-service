package catalog

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Sanki-funky/sales-service/internal/tenant"
	"github.com/Sanki-funky/sales-service/internal/usecase"
)

var (
	tenantA    = uuid.MustParse("0193f3c2-1111-7000-8000-00000000000a")
	cappuccino = uuid.MustParse("0193f3c2-3333-7000-8000-000000000001")
	croissant  = uuid.MustParse("0193f3c2-3333-7000-8000-000000000002")
	newDish    = uuid.MustParse("0193f3c2-3333-7000-8000-000000000003") // on the menu, no recipe yet
	unknown    = uuid.MustParse("0193f3c2-3333-7000-8000-0000000000ff") // not on the menu
)

// fakeCatalog is a small catalog-service: three products, two with recipes.
// It answers like the real one, including 400 without a tenant, and records
// the paths it was asked for.
type fakeCatalog struct {
	mu    sync.Mutex
	paths []string

	productsStatus int           // when set, GET /products answers this
	recipeStatus   int           // when set, every recipe answers this
	delay          time.Duration // wait before answering
}

func (f *fakeCatalog) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.paths = append(f.paths, r.URL.Path)
	f.mu.Unlock()

	if f.delay > 0 {
		select {
		case <-time.After(f.delay):
		case <-r.Context().Done():
			return
		}
	}
	if r.Header.Get("X-Tenant-ID") != tenantA.String() {
		http.Error(w, `{"title":"Bad Request","status":400,"detail":"the X-Tenant-ID header is required"}`, http.StatusBadRequest)
		return
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /products", func(w http.ResponseWriter, _ *http.Request) {
		if f.productsStatus != 0 {
			w.WriteHeader(f.productsStatus)
			return
		}
		fmt.Fprintf(w, `{"items": [
			{"id": %q, "name": "Cappuccino", "priceCents": 350, "createdAt": "2026-12-14T09:00:00Z"},
			{"id": %q, "name": "Croissant", "priceCents": 220, "createdAt": "2026-12-14T09:00:00Z"},
			{"id": %q, "name": "New dish", "priceCents": 990, "createdAt": "2026-12-14T09:00:00Z"}
		]}`, cappuccino, croissant, newDish)
	})
	mux.HandleFunc("GET /products/{id}/recipe", func(w http.ResponseWriter, r *http.Request) {
		if f.recipeStatus != 0 {
			w.WriteHeader(f.recipeStatus)
			return
		}
		switch r.PathValue("id") {
		case cappuccino.String():
			fmt.Fprint(w, `{"id": "0193f3c2-4444-7000-8000-000000000001", "version": 1, "lines": []}`)
		case croissant.String():
			fmt.Fprint(w, `{"id": "0193f3c2-4444-7000-8000-000000000002", "version": 3, "lines": []}`)
		default:
			http.Error(w, `{"title":"Not Found","status":404,"detail":"recipe not found"}`, http.StatusNotFound)
		}
	})
	mux.ServeHTTP(w, r)
}

func (f *fakeCatalog) asked() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.paths...)
}

// start runs the fake catalog and returns a client for it.
func start(t *testing.T, fake *fakeCatalog) *Client {
	t.Helper()
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	return NewClient(server.URL, time.Second)
}

func asTenant() context.Context {
	return tenant.WithID(context.Background(), tenantA)
}

func TestProductsReturnsPriceAndRecipeVersion(t *testing.T) {
	client := start(t, &fakeCatalog{})
	got, err := client.Products(asTenant(), []uuid.UUID{cappuccino, croissant})
	if err != nil {
		t.Fatal(err)
	}
	want := map[uuid.UUID]usecase.ProductInfo{
		cappuccino: {PriceCents: 350, RecipeVersion: 1},
		croissant:  {PriceCents: 220, RecipeVersion: 3},
	}
	if len(got) != len(want) || got[cappuccino] != want[cappuccino] || got[croissant] != want[croissant] {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

// A product that isn't on the menu, or has no recipe, is simply missing:
// the use case turns that into a 422 for that line.
func TestProductsLeavesOutWhatCantBeSold(t *testing.T) {
	fake := &fakeCatalog{}
	client := start(t, fake)
	got, err := client.Products(asTenant(), []uuid.UUID{cappuccino, newDish, unknown})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[cappuccino].RecipeVersion != 1 {
		t.Errorf("got %+v, want only the cappuccino", got)
	}
	// The unknown product isn't on the menu, so no recipe is asked for it.
	for _, path := range fake.asked() {
		if path == "/products/"+unknown.String()+"/recipe" {
			t.Error("asked for the recipe of a product that isn't on the menu")
		}
	}
}

func TestProductsWhenCatalogFails(t *testing.T) {
	tests := []struct {
		name            string
		fake            *fakeCatalog
		wantUnavailable bool
	}{
		{"products 500", &fakeCatalog{productsStatus: http.StatusInternalServerError}, true},
		{"products 503", &fakeCatalog{productsStatus: http.StatusServiceUnavailable}, true},
		{"recipe 500", &fakeCatalog{recipeStatus: http.StatusInternalServerError}, true},
		// A 400 means sales sent a bad request: a bug, not an outage.
		{"products 400", &fakeCatalog{productsStatus: http.StatusBadRequest}, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := start(t, test.fake).Products(asTenant(), []uuid.UUID{cappuccino})
			if err == nil {
				t.Fatal("expected an error")
			}
			if got := errors.Is(err, usecase.ErrCatalogUnavailable); got != test.wantUnavailable {
				t.Errorf("errors.Is(ErrCatalogUnavailable) = %v, want %v; err = %v", got, test.wantUnavailable, err)
			}
		})
	}
}

func TestProductsWhenCatalogIsDown(t *testing.T) {
	server := httptest.NewServer(&fakeCatalog{})
	server.Close() // nothing listens on that port any more
	_, err := NewClient(server.URL, time.Second).Products(asTenant(), []uuid.UUID{cappuccino})
	if !errors.Is(err, usecase.ErrCatalogUnavailable) {
		t.Errorf("err = %v, want ErrCatalogUnavailable", err)
	}
}

// A slow catalog must not hold up the till: after the timeout the sale
// fails with ErrCatalogUnavailable.
func TestProductsGivesUpAfterTheTimeout(t *testing.T) {
	server := httptest.NewServer(&fakeCatalog{delay: 5 * time.Second})
	t.Cleanup(server.Close)
	client := NewClient(server.URL, 50*time.Millisecond)

	started := time.Now()
	_, err := client.Products(asTenant(), []uuid.UUID{cappuccino})
	if !errors.Is(err, usecase.ErrCatalogUnavailable) {
		t.Errorf("err = %v, want ErrCatalogUnavailable", err)
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Errorf("took %v, want about the 50ms timeout", elapsed)
	}
}

// Without the tenant the fake (like the real catalog) answers 400, so this
// test only passes because the client sends X-Tenant-ID.
func TestProductsSendsTheTenant(t *testing.T) {
	if _, err := start(t, &fakeCatalog{}).Products(asTenant(), []uuid.UUID{cappuccino}); err != nil {
		t.Fatal(err)
	}
}

func TestProductsNeedsATenant(t *testing.T) {
	_, err := start(t, &fakeCatalog{}).Products(context.Background(), []uuid.UUID{cappuccino})
	if !errors.Is(err, tenant.ErrMissing) {
		t.Errorf("err = %v, want tenant.ErrMissing", err)
	}
}

func TestBaseURLMayEndWithASlash(t *testing.T) {
	server := httptest.NewServer(&fakeCatalog{})
	t.Cleanup(server.Close)
	got, err := NewClient(server.URL+"/", time.Second).Products(asTenant(), []uuid.UUID{cappuccino})
	if err != nil || len(got) != 1 {
		t.Errorf("got %+v, err %v; want the cappuccino", got, err)
	}
}
