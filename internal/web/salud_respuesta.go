package web

// Respuesta a la comunidad en el resumen de un periodo (community/salud_respuesta.go): la tabla y las descargas.

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"

	"jighub/internal/community"
)

// serveResponseDownload contesta las cifras como archivo si format es csv o json. scope es «org» u «org/proyecto».
func serveResponseDownload(w http.ResponseWriter, r *http.Request, format, scope string, h community.ResponseHealth) bool {
	name := "respuesta-" + strings.ReplaceAll(scope, "/", "-")
	var err error
	switch format {
	case "csv":
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`.csv"`)
		err = community.WriteResponseCSV(w, h)
	case "json":
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`.json"`)
		err = json.NewEncoder(w).Encode(struct {
			Scope string `json:"scope"`
			community.ResponseHealth
		}{scope, h})
	default:
		return false
	}
	if err != nil {
		slog.WarnContext(r.Context(), "descarga de las cifras de respuesta", "error", err)
	}
	return true
}
