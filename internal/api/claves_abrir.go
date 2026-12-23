package api

import (
	"errors"
	"net/http"

	"jighub/internal/claves"
)

// revealDesc describe el aviso de claves en las rutas que hacen que más gente vea un proyecto.
const revealDesc = "Si con esto lo ve más gente, antes se mira toda la historia, la de todos los troncos. Con claves sin resolver: " +
	"422 `possible_secret` con `error.details.findings` (archivo, línea, `at` y tipo; nunca el valor) y no se cambia nada: cámbialas y márcalas, " +
	"o repite con `allow_secrets` y las rutas de `error.details.set`; queda en la auditoría quién lo confirmó. Si la historia es grande, " +
	"409 `secrets_scan_running` con `error.details.progress`: se sigue mirando en segundo plano y no se abre hasta que acabe; repite. " +
	"Si no se puede mirar: 503 `secrets_scan_failed`."

// failReveal contesta si err es el aviso de claves antes de abrir (claves.Stop), y dice si lo hizo.
func (a *API) failReveal(w http.ResponseWriter, err error) bool {
	var stop *claves.Stop
	if !errors.As(err, &stop) {
		return false
	}
	w.Header().Set("Cache-Control", "no-store") // dice dónde hay claves
	switch {
	case stop.Failed:
		fail(w, http.StatusServiceUnavailable, "secrets_scan_failed", stop.Error())
	case stop.Running:
		failDetails(w, http.StatusConflict, "secrets_scan_running", stop.Error(),
			map[string]any{"progress": map[string]any{"done": stop.Done, "total": stop.Total}})
	case stop.Full:
		failDetails(w, http.StatusConflict, "secrets_unresolved", stop.Error(), map[string]any{"findings": stop.Findings})
	default:
		failDetails(w, http.StatusUnprocessableEntity, "possible_secret", stop.Error(), map[string]any{
			"paths": stop.Paths(), "findings": stop.Findings, "unchecked": stop.Unchecked, "set": map[string]any{"allow_secrets": stop.Paths()}})
	}
	return true
}
