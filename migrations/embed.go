// Package migrations lleva las migraciones de goose dentro del binario.
package migrations

import "embed"

// FS contiene los archivos .sql de goose.
//
//go:embed *.sql
var FS embed.FS
