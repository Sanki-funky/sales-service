package events

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Sanki-funky/sales-service/internal/domain"
)

// The JSON must be exactly the example in api/events/README.md: inventory
// and reporting are written against it.
func TestSaleCompletedMatchesTheContract(t *testing.T) {
	event := domain.SaleCompleted{
		EventID:    uuid.MustParse("0193f3c2-7777-7000-8000-000000000001"),
		OccurredAt: time.Date(2026, 12, 15, 11, 30, 0, 0, time.FixedZone("CET", 3600)),
		TenantID:   uuid.MustParse("0193f3c2-1111-7000-8000-00000000000a"),
		LocationID: uuid.MustParse("0193f3c2-5555-7000-8000-000000000001"),
		SaleID:     uuid.MustParse("0193f3c2-6666-7000-8000-000000000001"),
		Lines: []domain.SaleLine{{
			ProductID:      uuid.MustParse("0193f3c2-3333-7000-8000-000000000001"),
			Quantity:       2,
			RecipeVersion:  1,
			UnitPriceCents: 350,
		}},
	}
	got, err := SaleCompleted(event)
	if err != nil {
		t.Fatal(err)
	}
	want := `{
	  "eventId": "0193f3c2-7777-7000-8000-000000000001",
	  "eventType": "sales.completed",
	  "schemaVersion": 1,
	  "occurredAt": "2026-12-15T10:30:00Z",
	  "tenantId": "0193f3c2-1111-7000-8000-00000000000a",
	  "locationId": "0193f3c2-5555-7000-8000-000000000001",
	  "saleId": "0193f3c2-6666-7000-8000-000000000001",
	  "lines": [{
	    "productId": "0193f3c2-3333-7000-8000-000000000001",
	    "quantity": 2,
	    "recipeVersion": 1,
	    "unitPriceCents": 350
	  }]
	}`
	if !sameJSON(t, got, []byte(want)) {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func sameJSON(t *testing.T, a, b []byte) bool {
	t.Helper()
	var x, y any
	if err := json.Unmarshal(a, &x); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &y); err != nil {
		t.Fatal(err)
	}
	ja, _ := json.Marshal(x)
	jb, _ := json.Marshal(y)
	return string(ja) == string(jb)
}
