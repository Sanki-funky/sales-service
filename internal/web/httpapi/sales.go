package httpapi

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/Sanki-funky/sales-service/internal/domain"
	"github.com/Sanki-funky/sales-service/internal/usecase"
)

// saleHandlers maps HTTP requests to the sale use cases.
type saleHandlers struct {
	sales  *usecase.Sales
	logger *slog.Logger
}

type saleLineResponse struct {
	ProductID      uuid.UUID `json:"productId"`
	Quantity       int       `json:"quantity"`
	UnitPriceCents int       `json:"unitPriceCents"`
	RecipeVersion  int       `json:"recipeVersion"`
}

type saleResponse struct {
	ID         uuid.UUID          `json:"id"`
	LocationID uuid.UUID          `json:"locationId"`
	Lines      []saleLineResponse `json:"lines"`
	TotalCents int                `json:"totalCents"`
	CreatedAt  time.Time          `json:"createdAt"`
}

type saleListResponse struct {
	Items []saleResponse `json:"items"`
}

func toSaleResponse(sale domain.Sale) saleResponse {
	lines := make([]saleLineResponse, 0, len(sale.Lines))
	for _, line := range sale.Lines {
		lines = append(lines, saleLineResponse{
			ProductID:      line.ProductID,
			Quantity:       line.Quantity,
			UnitPriceCents: line.UnitPriceCents,
			RecipeVersion:  line.RecipeVersion,
		})
	}
	return saleResponse{
		ID:         sale.ID,
		LocationID: sale.LocationID,
		Lines:      lines,
		TotalCents: sale.TotalCents(),
		CreatedAt:  sale.CreatedAt,
	}
}

type createSaleRequest struct {
	LocationID uuid.UUID `json:"locationId"`
	Lines      []struct {
		ProductID uuid.UUID `json:"productId"`
		Quantity  int       `json:"quantity"`
	} `json:"lines"`
}

// create handles POST /sales: it records a sale.
func (h saleHandlers) create(w http.ResponseWriter, r *http.Request) {
	var body createSaleRequest
	if err := decodeJSON(w, r, &body); err != nil {
		writeProblem(w, http.StatusBadRequest, err.Error())
		return
	}
	input := usecase.CreateSale{LocationID: body.LocationID}
	for _, line := range body.Lines {
		input.Items = append(input.Items, domain.Item{ProductID: line.ProductID, Quantity: line.Quantity})
	}
	sale, err := h.sales.Create(r.Context(), input)
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, toSaleResponse(sale))
}

// list handles GET /sales?locationId=…&limit=…: the newest sales first.
func (h saleHandlers) list(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	var input usecase.ListSales
	if raw := query.Get("locationId"); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil || len(raw) != 36 {
			writeProblem(w, http.StatusBadRequest, "locationId must be a UUID")
			return
		}
		input.LocationID = id
	}
	if raw := query.Get("limit"); raw != "" {
		limit, err := strconv.Atoi(raw)
		if err != nil || limit < 1 || limit > usecase.MaxListLimit {
			writeProblem(w, http.StatusBadRequest, fmt.Sprintf("limit must be a whole number from 1 to %d", usecase.MaxListLimit))
			return
		}
		input.Limit = limit
	}
	sales, err := h.sales.List(r.Context(), input)
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	// make, not a nil slice, so an empty list is [] and not null.
	response := saleListResponse{Items: make([]saleResponse, 0, len(sales))}
	for _, sale := range sales {
		response.Items = append(response.Items, toSaleResponse(sale))
	}
	writeJSON(w, http.StatusOK, response)
}

// writeError turns a use case error into a response. Unexpected errors are
// logged, and the client only gets a generic message.
func (h saleHandlers) writeError(w http.ResponseWriter, r *http.Request, err error) {
	var invalid *domain.ValidationError
	switch {
	case errors.As(err, &invalid):
		writeProblem(w, http.StatusUnprocessableEntity, invalid.Error())
	case errors.Is(err, usecase.ErrCatalogUnavailable):
		// Logged, because it means catalog or the network has a problem.
		h.logger.WarnContext(r.Context(), "catalog unavailable", slog.Any("error", err))
		writeProblem(w, http.StatusServiceUnavailable, usecase.ErrCatalogUnavailable.Error())
	default:
		h.logger.ErrorContext(r.Context(), "request failed",
			slog.String("method", r.Method), slog.String("path", r.URL.Path), slog.Any("error", err))
		writeProblem(w, http.StatusInternalServerError, "something went wrong; try again later")
	}
}
