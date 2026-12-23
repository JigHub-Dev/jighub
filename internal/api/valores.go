package api

// Un valor fuera de una lista cerrada contesta diciendo cuáles valen, en el mensaje y en `error.details.allowed`. La lista que
// se pasa aquí es la misma con la que se comprueba.

import (
	"maps"
	"net/http"
	"slices"
	"strings"

	"jighub/internal/boards"
	"jighub/internal/campoerr"
	"jighub/internal/oauthsrv"
)

// oneOfChoices lee la lista como se dice: «a, b o c».
func oneOfChoices(allowed []string) string {
	if n := len(allowed); n > 1 {
		return strings.Join(allowed[:n-1], ", ") + " o " + allowed[n-1]
	}
	return strings.Join(allowed, "")
}

// failChoice es el «no» a un valor de field que no está en allowed.
func failChoice(w http.ResponseWriter, status int, code, field string, allowed []string) {
	failDetails(w, status, code, "`"+field+"` es "+oneOfChoices(allowed)+".", campoerr.Dato{Field: field, Allowed: allowed})
}

// knownChoice comprueba que value, si viene, esté en allowed; con falso ya contestó.
func knownChoice(w http.ResponseWriter, status int, code, field, value string, allowed []string) bool {
	if value == "" || slices.Contains(allowed, value) {
		return true
	}
	failChoice(w, status, code, field, allowed)
	return false
}

// namedKeys son las claves de m que se pueden escribir, en orden.
func namedKeys(m map[string]string) []string {
	return slices.DeleteFunc(slices.Sorted(maps.Keys(m)), func(k string) bool { return k == "" })
}

// boardChartKeys son los valores de `by` en las gráficas: las dimensiones fijas y los campos por nombre.
func boardChartKeys(d *boards.Data) []string {
	var keys []string
	for _, dim := range d.Dimensions() {
		if f, ok := fieldFrom(d, dim.Key); ok {
			keys = append(keys, f.Name)
		} else {
			keys = append(keys, dim.Key)
		}
	}
	return keys
}

// appCategoryKeys son las categorías del directorio de aplicaciones.
func appCategoryKeys() []string {
	keys := make([]string, 0, len(oauthsrv.Categories))
	for _, c := range oauthsrv.Categories {
		keys = append(keys, c.Key)
	}
	return keys
}
