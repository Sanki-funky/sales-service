package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/Sanki-funky/sales-service/internal/domain"
	"github.com/Sanki-funky/sales-service/internal/usecase"
)

// memorySaleRepo is an in-memory usecase.SaleRepository, enough to test the
// HTTP layer without a database.
type memorySaleRepo struct {
	mu     sync.Mutex
	sales  []domain.Sale
	events []domain.SaleCompleted
	err    error // returned by every call when set
}

func (m *memorySaleRepo) Create(_ context.Context, sale domain.Sale, event domain.SaleCompleted) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return m.err
	}
	m.sales = append(m.sales, sale)
	m.events = append(m.events, event)
	return nil
}

func (m *memorySaleRepo) List(_ context.Context, tenantID, locationID uuid.UUID, limit int) ([]domain.Sale, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return nil, m.err
	}
	var found []domain.Sale
	for _, sale := range slices.Backward(m.sales) {
		if sale.TenantID == tenantID && (locationID == uuid.Nil || sale.LocationID == locationID) && len(found) < limit {
			found = append(found, sale)
		}
	}
	return found, nil
}

// fakeCatalog answers from a map, or fails with err when it's set.
type fakeCatalog struct {
	products map[uuid.UUID]usecase.ProductInfo
	err      error
}

func (f *fakeCatalog) Products(_ context.Context, ids []uuid.UUID) (map[uuid.UUID]usecase.ProductInfo, error) {
	if f.err != nil {
		return nil, f.err
	}
	found := map[uuid.UUID]usecase.ProductInfo{}
	for _, id := range ids {
		if info, ok := f.products[id]; ok {
			found[id] = info
		}
	}
	return found, nil
}

const (
	tenantA    = "0193f3c2-1111-7000-8000-00000000000a"
	tenantB    = "0193f3c2-1111-7000-8000-00000000000b"
	locationA  = "0193f3c2-5555-7000-8000-000000000001"
	locationB  = "0193f3c2-5555-7000-8000-000000000002"
	cappuccino = "0193f3c2-3333-7000-8000-000000000001"
	croissant  = "0193f3c2-3333-7000-8000-000000000002"
)

// withMenu puts a cappuccino (3.50, recipe v1) and a croissant (2.20,
// recipe v3) into the fake catalog.
func (api testAPI) withMenu() testAPI {
	api.catalog.products[uuid.MustParse(cappuccino)] = usecase.ProductInfo{PriceCents: 350, RecipeVersion: 1}
	api.catalog.products[uuid.MustParse(croissant)] = usecase.ProductInfo{PriceCents: 220, RecipeVersion: 3}
	return api
}

// call sends a request as the given tenant; an empty tenant sends no header.
func (api testAPI) call(method, path, tenantID, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	if tenantID != "" {
		request.Header.Set(TenantHeader, tenantID)
	}
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	api.handler.ServeHTTP(response, request)
	return response
}

func saleBody(location string, lines ...string) string {
	return fmt.Sprintf(`{"locationId": %q, "lines": [%s]}`, location, strings.Join(lines, ","))
}

func line(product string, quantity int) string {
	return fmt.Sprintf(`{"productId": %q, "quantity": %d}`, product, quantity)
}

func decode[T any](t *testing.T, response *httptest.ResponseRecorder) T {
	t.Helper()
	var body T
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("body %q is not the expected JSON: %v", response.Body.String(), err)
	}
	return body
}

func expectProblem(t *testing.T, response *httptest.ResponseRecorder, status int, detailContains string) {
	t.Helper()
	if response.Code != status {
		t.Fatalf("status = %d, want %d; body %s", response.Code, status, response.Body.String())
	}
	if got := response.Header().Get("Content-Type"); got != "application/problem+json" {
		t.Errorf("Content-Type = %q, want application/problem+json", got)
	}
	body := decode[problem](t, response)
	if body.Status != status || !strings.Contains(body.Detail, detailContains) {
		t.Errorf("problem = %+v, want status %d and a detail containing %q", body, status, detailContains)
	}
}

func TestCreateSale(t *testing.T) {
	api := newTestAPI().withMenu()
	response := api.call(http.MethodPost, "/sales", tenantA,
		saleBody(locationA, line(cappuccino, 2), line(croissant, 1)))
	if response.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201; body %s", response.Code, response.Body.String())
	}
	sale := decode[saleResponse](t, response)
	want := []saleLineResponse{
		{ProductID: uuid.MustParse(cappuccino), Quantity: 2, UnitPriceCents: 350, RecipeVersion: 1},
		{ProductID: uuid.MustParse(croissant), Quantity: 1, UnitPriceCents: 220, RecipeVersion: 3},
	}
	if sale.ID == uuid.Nil || sale.LocationID.String() != locationA || !slices.Equal(sale.Lines, want) ||
		sale.TotalCents != 920 || sale.CreatedAt.IsZero() {
		t.Errorf("sale = %+v", sale)
	}
	if len(api.repo.events) != 1 || api.repo.events[0].SaleID != sale.ID {
		t.Errorf("events = %+v, want one sales.completed for the sale", api.repo.events)
	}
}

func TestCreateSaleRejectsBadRequests(t *testing.T) {
	api := newTestAPI().withMenu()
	unknown := "0193f3c2-3333-7000-8000-0000000000ff"
	tests := []struct {
		name   string
		body   string
		status int
		detail string
	}{
		{"not JSON", `{"locationId": ,}`, http.StatusBadRequest, "not valid JSON"},
		{"unknown field", `{"locationId": "` + locationA + `", "lines": [], "price": 1}`, http.StatusBadRequest, "price"},
		{"location not a UUID", `{"locationId": "bar", "lines": []}`, http.StatusBadRequest, "invalid body"},
		{"no location", `{"lines": [` + line(cappuccino, 1) + `]}`, http.StatusUnprocessableEntity, "locationId"},
		{"no lines", saleBody(locationA), http.StatusUnprocessableEntity, "lines"},
		{"zero quantity", saleBody(locationA, line(cappuccino, 0)), http.StatusUnprocessableEntity, "lines[0].quantity"},
		{"product twice", saleBody(locationA, line(cappuccino, 1), line(cappuccino, 1)), http.StatusUnprocessableEntity, "lines[1].productId"},
		{"unknown product", saleBody(locationA, line(cappuccino, 1), line(unknown, 1)), http.StatusUnprocessableEntity, "lines[1].productId: no such product"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			expectProblem(t, api.call(http.MethodPost, "/sales", tenantA, test.body), test.status, test.detail)
		})
	}
	if len(api.repo.sales) != 0 {
		t.Errorf("saved %d sales, want none", len(api.repo.sales))
	}
}

func TestCreateSaleWhileCatalogIsDown(t *testing.T) {
	api := newTestAPI()
	api.catalog.err = fmt.Errorf("%w: dial tcp 10.0.0.7:8080: connection refused", usecase.ErrCatalogUnavailable)
	response := api.call(http.MethodPost, "/sales", tenantA, saleBody(locationA, line(cappuccino, 1)))
	expectProblem(t, response, http.StatusServiceUnavailable, "catalog is unavailable")
	if strings.Contains(response.Body.String(), "10.0.0.7") {
		t.Error("the response shows the internal error")
	}
	if !strings.Contains(api.logs.String(), "10.0.0.7") {
		t.Error("the catalog error was not logged")
	}
}

func TestListSalesNewestFirst(t *testing.T) {
	api := newTestAPI().withMenu()
	first := decode[saleResponse](t, api.call(http.MethodPost, "/sales", tenantA, saleBody(locationA, line(cappuccino, 1))))
	second := decode[saleResponse](t, api.call(http.MethodPost, "/sales", tenantA, saleBody(locationB, line(croissant, 2))))

	response := api.call(http.MethodGet, "/sales", tenantA, "")
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", response.Code)
	}
	list := decode[saleListResponse](t, response)
	if len(list.Items) != 2 || list.Items[0].ID != second.ID || list.Items[1].ID != first.ID {
		t.Errorf("items = %+v, want the second sale, then the first", list.Items)
	}
}

func TestListSalesFilters(t *testing.T) {
	api := newTestAPI().withMenu()
	for range 3 {
		api.call(http.MethodPost, "/sales", tenantA, saleBody(locationA, line(cappuccino, 1)))
	}
	api.call(http.MethodPost, "/sales", tenantA, saleBody(locationB, line(cappuccino, 1)))

	atA := decode[saleListResponse](t, api.call(http.MethodGet, "/sales?locationId="+locationA, tenantA, ""))
	if len(atA.Items) != 3 {
		t.Errorf("got %d sales at location A, want 3", len(atA.Items))
	}
	limited := decode[saleListResponse](t, api.call(http.MethodGet, "/sales?limit=2", tenantA, ""))
	if len(limited.Items) != 2 {
		t.Errorf("got %d sales with limit=2, want 2", len(limited.Items))
	}
}

func TestListSalesRejectsBadQueries(t *testing.T) {
	api := newTestAPI()
	for _, query := range []string{"locationId=bar", "limit=0", "limit=101", "limit=ten"} {
		t.Run(query, func(t *testing.T) {
			expectProblem(t, api.call(http.MethodGet, "/sales?"+query, tenantA, ""), http.StatusBadRequest, "")
		})
	}
}

func TestListSalesIsAnEmptyArrayNotNull(t *testing.T) {
	response := newTestAPI().call(http.MethodGet, "/sales", tenantA, "")
	if body := strings.TrimSpace(response.Body.String()); body != `{"items":[]}` {
		t.Errorf("body = %s, want {\"items\":[]}", body)
	}
}

func TestTenantsOnlySeeTheirOwnSales(t *testing.T) {
	api := newTestAPI().withMenu()
	api.call(http.MethodPost, "/sales", tenantA, saleBody(locationA, line(cappuccino, 1)))
	list := decode[saleListResponse](t, api.call(http.MethodGet, "/sales", tenantB, ""))
	if len(list.Items) != 0 {
		t.Errorf("tenant B sees %d of tenant A's sales", len(list.Items))
	}
}

func TestSaleRoutesNeedATenant(t *testing.T) {
	api := newTestAPI()
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		expectProblem(t, api.call(method, "/sales", "", ""), http.StatusBadRequest, "X-Tenant-ID")
	}
}

func TestUnexpectedErrorsAreLoggedButNotShown(t *testing.T) {
	api := newTestAPI()
	api.repo.err = errors.New("connection to 10.0.0.7 refused")
	response := api.call(http.MethodGet, "/sales", tenantA, "")
	expectProblem(t, response, http.StatusInternalServerError, "something went wrong")
	if strings.Contains(response.Body.String(), "10.0.0.7") {
		t.Error("the response shows the internal error")
	}
	if !strings.Contains(api.logs.String(), "10.0.0.7") {
		t.Error("the internal error was not logged")
	}
}
