// Package migrations holds sales-service's database schema changes as SQL
// files. They are embedded in the binary, so `sales-service migrate` needs
// nothing else to run. README.md explains how to write one.
package migrations

import "embed"

// FS holds the migrations: the files named like 00001_create_sales.sql.
//
// There are no migrations yet, and a //go:embed pattern that matches nothing
// doesn't compile, so for now it embeds only README.md, which goose ignores.
// Change the pattern to *.sql together with the first migration.
//
//go:embed README.md
var FS embed.FS
