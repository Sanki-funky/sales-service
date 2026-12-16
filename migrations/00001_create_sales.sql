-- +goose Up
-- One sale at the till, at one location. Sales never change once recorded:
-- a cancellation will be a separate record, not an update.
CREATE TABLE sales (
    -- A UUIDv7, so ids sort by creation time.
    id          UUID PRIMARY KEY,
    -- The owning company. No foreign key: tenants live in tenant-service's database.
    tenant_id   UUID NOT NULL,
    -- The bar or café. No foreign key: locations aren't stored in this database.
    location_id UUID NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL
);

-- GET /sales lists a tenant's newest sales, optionally at one location.
-- tenant_id first, so these also serve every "WHERE tenant_id = ..." query.
CREATE INDEX sales_tenant_created_idx ON sales (tenant_id, created_at DESC, id DESC);
CREATE INDEX sales_tenant_location_created_idx ON sales (tenant_id, location_id, created_at DESC, id DESC);

-- What one sale contained: "2 × cappuccino at 3.50, recipe version 1".
CREATE TABLE sale_lines (
    sale_id          UUID NOT NULL REFERENCES sales (id),
    tenant_id        UUID NOT NULL,
    -- The line's position in the sale, from 0, so lines come back in the
    -- order the till sent them.
    line_no          INTEGER NOT NULL CHECK (line_no >= 0),
    -- A catalog product. No foreign key: products live in catalog's database.
    product_id       UUID NOT NULL,
    quantity         INTEGER NOT NULL CHECK (quantity > 0),
    -- The menu price when it was sold, in cents. An integer, so sums are exact.
    unit_price_cents INTEGER NOT NULL CHECK (unit_price_cents >= 0),
    -- The catalog recipe version when it was sold. Inventory deducts exactly
    -- this version's ingredients.
    recipe_version   INTEGER NOT NULL CHECK (recipe_version > 0),
    PRIMARY KEY (sale_id, line_no),
    -- Each product appears once per sale.
    UNIQUE (sale_id, product_id)
);
CREATE INDEX sale_lines_tenant_id_idx ON sale_lines (tenant_id);

-- +goose Down
DROP TABLE sale_lines;
DROP TABLE sales;
