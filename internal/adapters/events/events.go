// Package events turns domain events into the JSON that other services
// read. The JSON is a contract: it must match the schemas in api/events.
package events

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"

	"github.com/Sanki-funky/sales-service/internal/domain"
)

// saleCompletedV1 is api/events/sales.completed.v1.schema.json.
type saleCompletedV1 struct {
	EventID       uuid.UUID           `json:"eventId"`
	EventType     string              `json:"eventType"`
	SchemaVersion int                 `json:"schemaVersion"`
	OccurredAt    time.Time           `json:"occurredAt"`
	TenantID      uuid.UUID           `json:"tenantId"`
	LocationID    uuid.UUID           `json:"locationId"`
	SaleID        uuid.UUID           `json:"saleId"`
	Lines         []saleCompletedLine `json:"lines"`
}

type saleCompletedLine struct {
	ProductID      uuid.UUID `json:"productId"`
	Quantity       int       `json:"quantity"`
	RecipeVersion  int       `json:"recipeVersion"`
	UnitPriceCents int       `json:"unitPriceCents"`
}

// SaleCompleted returns the event as sales.completed version 1 JSON.
func SaleCompleted(event domain.SaleCompleted) ([]byte, error) {
	lines := make([]saleCompletedLine, len(event.Lines))
	for i, line := range event.Lines {
		lines[i] = saleCompletedLine{
			ProductID:      line.ProductID,
			Quantity:       line.Quantity,
			RecipeVersion:  line.RecipeVersion,
			UnitPriceCents: line.UnitPriceCents,
		}
	}
	return json.Marshal(saleCompletedV1{
		EventID:       event.EventID,
		EventType:     domain.SaleCompletedSubject,
		SchemaVersion: 1,
		OccurredAt:    event.OccurredAt.UTC(),
		TenantID:      event.TenantID,
		LocationID:    event.LocationID,
		SaleID:        event.SaleID,
		Lines:         lines,
	})
}
