package domain

import (
	"time"

	"github.com/google/uuid"
)

// SaleCompletedSubject is the NATS subject of SaleCompleted events.
const SaleCompletedSubject = "sales.completed"

// SaleCompleted tells other services that a sale was recorded. Inventory
// deducts the ingredients of each line's recipe version; reporting will
// count the revenue. Its JSON form is the contract in
// api/events/sales.completed.v1.schema.json; the adapter that writes the
// outbox does that mapping.
type SaleCompleted struct {
	// EventID is unique per event and stays the same on every redelivery,
	// so consumers can process each event once.
	EventID    uuid.UUID
	OccurredAt time.Time
	TenantID   uuid.UUID
	LocationID uuid.UUID
	SaleID     uuid.UUID
	Lines      []SaleLine
}

// NewSaleCompleted builds the event for a recorded sale. It happened when
// the sale was recorded, not when the event is published.
func NewSaleCompleted(eventID uuid.UUID, sale Sale) SaleCompleted {
	return SaleCompleted{
		EventID:    eventID,
		OccurredAt: sale.CreatedAt,
		TenantID:   sale.TenantID,
		LocationID: sale.LocationID,
		SaleID:     sale.ID,
		Lines:      append([]SaleLine(nil), sale.Lines...),
	}
}
