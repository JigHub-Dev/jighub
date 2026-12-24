package web

import (
	"net/http"
	"strings"
)

// changedMeanwhile dice si alguno de los campos que el formulario trae con su «_antes» (lo que se veía al pintarlo) ya es otro
// en lo guardado (now) y tampoco es lo que se manda: guardar lo pisaría sin que nadie se entere.
func changedMeanwhile(r *http.Request, now map[string]string) bool {
	lf := func(s string) string { return strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n")) }
	for field, cur := range now {
		if r.PostForm.Has(field+"_antes") && lf(r.PostFormValue(field+"_antes")) != lf(cur) && lf(r.PostFormValue(field)) != lf(cur) {
			return true
		}
	}
	return false
}
