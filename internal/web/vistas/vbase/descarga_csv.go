package vbase

import (
	"context"

	"jighub/internal/textos"
)

const (
	CsvRowCap    = 5000 // filas de un archivo
	CsvPerMinute = 10   // descargas por persona y minuto, en cada pantalla
)

// csvCutNotice es lo que dice la pantalla cuando el archivo no cabe entero.
func CsvCutNotice(ctx context.Context, total int) string {
	return textos.EntregaBCsvTraera.T(ctx, CsvRowCap, total)
}
