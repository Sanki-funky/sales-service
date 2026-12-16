# Migrations

SQL files that change sales-service's database schema, applied in version order by
[goose](https://github.com/pressly/goose). They are embedded in the binary, and
`sales-service migrate` applies the ones the database doesn't have yet. In Kubernetes an
initContainer runs it before the API starts. Locally:

```sh
go run ./cmd/api migrate
```

## Adding one

Name the file `<version>_<what it does>.sql`, with the next free five-digit version, for example
`00003_add_sale_notes.sql`. Each file has an up part and a down part that undoes it:

```sql
-- +goose Up
CREATE TABLE sale_notes (
    sale_id   UUID NOT NULL REFERENCES sales (id),
    tenant_id UUID NOT NULL,
    note      TEXT NOT NULL
);
CREATE INDEX sale_notes_tenant_id_idx ON sale_notes (tenant_id);

-- +goose Down
DROP TABLE sale_notes;
```

[00001_create_sales.sql](00001_create_sales.sql) is a real example. The tests apply every migration, roll them all back and apply them again, so a broken down part fails CI.

Rules:

- **Never edit a migration that is on `main`.** dev and prod have already applied it and won't run
  it again. Add a new one instead.
- **Every table gets `tenant_id UUID NOT NULL`** with an index, and no foreign key (tenants live in
  tenant-service's database). See the platform
  [development guide](https://github.com/Sanki-funky/platform/blob/main/docs/development.md).
- **Keep changes backward-compatible.** During a rollout, old pods keep running against the new
  schema. To rename or drop a column: add the new one, deploy code that uses it, and drop the old
  one in a later migration.
- Each file runs in a transaction, so a failed migration leaves nothing half-applied.
