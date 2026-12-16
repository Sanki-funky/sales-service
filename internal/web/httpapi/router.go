// Package httpapi is the HTTP edge of the service: routing, health checks,
// metrics, request logging, the tenant middleware, the REST handlers and the
// server lifecycle.
package httpapi

import (
	"log/slog"
	"net/http"

	"github.com/Sanki-funky/sales-service/internal/usecase"
)

// NewRouter registers every route and wraps them in logging and metrics.
func NewRouter(logger *slog.Logger, readiness *Readiness, metrics *Metrics, sales *usecase.Sales) http.Handler {
	mux := http.NewServeMux()

	// Health and metrics don't belong to a tenant.
	mux.HandleFunc("GET /health/live", Live)
	mux.Handle("GET /health/ready", readiness)
	mux.Handle("GET /metrics", metrics.Handler())

	// API routes: each one goes through requireTenant. It wraps each route
	// rather than the whole mux, so the request log and metrics still see
	// the matched route pattern.
	saleAPI := saleHandlers{sales: sales, logger: logger}
	mux.Handle("POST /sales", requireTenant(http.HandlerFunc(saleAPI.create)))
	mux.Handle("GET /sales", requireTenant(http.HandlerFunc(saleAPI.list)))

	return Instrument(mux, logger, metrics)
}
