// Package domain holds sales' entities and business rules. It knows nothing
// about HTTP, SQL or NATS.
package domain

// ValidationError is input that breaks a business rule. Field names the
// input it's about, in the API's spelling, such as "lines[1].quantity".
type ValidationError struct {
	Field   string
	Message string
}

func (e *ValidationError) Error() string {
	return e.Field + ": " + e.Message
}
