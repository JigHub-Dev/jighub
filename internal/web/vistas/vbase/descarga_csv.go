package vbase

import (
	"fmt"
)

const (
	CsvRowCap    = 5000 // filas de un archivo
	CsvPerMinute = 10   // descargas por persona y minuto, en cada pantalla
)

// csvCutNotice es lo que dice la pantalla cuando el archivo no cabe entero.
func CsvCutNotice(total int) string {
	return fmt.Sprintf("El CSV trae las primeras %d filas de %d; estrecha el filtro para bajar el resto.", CsvRowCap, total)
}
