// Package migrations holds sales-service's database schema changes as SQL
// files. They are embedded in the binary, so `sales-service migrate` needs
// nothing else to run. README.md explains how to write one.
package migrations

import "embed"

// FS holds the migrations: the files named like 00001_create_sales.sql.
//
//go:embed *.sql
var FS embed.FS
