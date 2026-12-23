package vtrabajo

import (
	"jighub/internal/web/vistas/vbase"
	"strconv"
	"strings"
)

// bulkTargetLabel avisa en la propia opción de que lo que se mueva allí se verá en público.
func bulkTargetLabel(t vbase.TransferTarget) string {
	if t.Visibility == "public" {
		return t.Slug + " (público)"
	}
	return t.Slug
}

// bulkSummary es el título del resultado: cuántos se aplicaron y cuántos se rechazaron.
func bulkSummary(r *vbase.BulkReportVM) string {
	parts := []string{}
	if n := len(r.Applied); n > 0 {
		parts = append(parts, vbase.Plural(n, "issue aplicado", "issues aplicados"))
	}
	if n := len(r.Same); n > 0 {
		parts = append(parts, vbase.Plural(n, "ya estaba así", "ya estaban así"))
	}
	if n := len(r.Rejected); n > 0 {
		parts = append(parts, vbase.Plural(n, "rechazado", "rechazados"))
	}
	return r.Action + ": " + strings.Join(parts, ", ")
}

// issueNumbers escribe «#3, #4 y #9».
func issueNumbers(ns []int) string {
	parts := make([]string, len(ns))
	for i, n := range ns {
		parts[i] = "#" + strconv.Itoa(n)
	}
	switch len(parts) {
	case 0:
		return ""
	case 1:
		return parts[0]
	}
	return strings.Join(parts[:len(parts)-1], ", ") + " y " + parts[len(parts)-1]
}
