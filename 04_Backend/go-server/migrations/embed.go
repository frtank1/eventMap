// Package migrations embeds the goose migrations (copies of the Kotlin server's Flyway V1–V18).
// New migrations are added here as 00019_*.sql and so on.
package migrations

import "embed"

//go:embed *.sql
var FS embed.FS
