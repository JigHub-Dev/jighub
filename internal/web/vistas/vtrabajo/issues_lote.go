package vtrabajo

import (
	"context"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"strconv"
	"strings"
)

// bulkTargetLabel avisa en la propia opción de que lo que se mueva allí se verá en público.
func bulkTargetLabel(ctx context.Context, t vbase.TransferTarget) string {
	if t.Visibility == "public" {
		return textos.IssuesNOpcionPublica.T(ctx, t.Slug)
	}
	return t.Slug
}

// bulkSummary es el título del resultado: cuántos se aplicaron y cuántos se rechazaron.
func bulkSummary(ctx context.Context, r *vbase.BulkReportVM) string {
	parts := []string{}
	if n := len(r.Applied); n > 0 {
		parts = append(parts, textos.IssuesNNAplicados.T(ctx, n))
	}
	if n := len(r.Same); n > 0 {
		same := textos.IssuesNNYaEstaban
		if r.ClosedToo {
			same = textos.IssuesNNSinCambio
		}
		parts = append(parts, same.T(ctx, n))
	}
	if n := len(r.Rejected); n > 0 {
		parts = append(parts, textos.IssuesNNRechazados.T(ctx, n))
	}
	return r.Action + ": " + strings.Join(parts, ", ")
}

// bulkSameWhy dice por qué no cambiaron los que se saltaron.
func bulkSameWhy(ctx context.Context, r *vbase.BulkReportVM) string {
	if r.ClosedToo {
		return textos.IssuesNYaEstabanOCerrados.T(ctx)
	}
	return textos.IssuesNYaEstaban.T(ctx)
}

// issueNumbers escribe «#3, #4 y #9».
func issueNumbers(ctx context.Context, ns []int) string {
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
	return strings.Join(parts[:len(parts)-1], ", ") + textos.IssuesNY.T(ctx) + parts[len(parts)-1]
}
