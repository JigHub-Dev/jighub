package vbase

import (
	"strconv"
)

// filesTabCount es el contador de la pestaña Archivos: «23», o «3 de 23 vistos» si la persona ya marcó alguno. La isla del
// diff lo reescribe con la misma forma (web/src/islands/diff.jsx, textoVistos).
func FilesTabCount(total, seen int) string {
	if seen <= 0 || total <= 0 {
		return strconv.Itoa(total)
	}
	if seen > total {
		seen = total
	}
	return strconv.Itoa(seen) + " de " + strconv.Itoa(total) + " vistos"
}
