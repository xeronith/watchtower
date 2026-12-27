// Package migrations embeds the SQL files in this directory so the collector
// binary can apply them on startup without shipping a separate SQL directory.
package migrations

import "embed"

// FS contains every *.sql file in migrations/, applied in lexical order.
//
//go:embed *.sql
var FS embed.FS
