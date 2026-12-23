package api

// Los «no» por estado (409) dicen además qué hacer. El paso que falta en el texto del servicio se pone aquí, desde un solo
// sitio, y se repite en `error.details.next`.
//
// Un paso no nombra nada de lo que haya al otro lado: un nombre ya usado no cuenta de quién es ni dónde está.

import (
	"errors"
	"net/http"
	"strings"

	"jighub/internal/analysis"
	"jighub/internal/approvals"
	"jighub/internal/boards"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/fragmentos"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/papelera"
	"jighub/internal/replies"
	"jighub/internal/revert"
	"jighub/internal/review"
	"jighub/internal/secreports"
)

var conflictSteps = []struct {
	err  error
	next string
}{
	{analysis.ErrState, "No hace falta cambiarlo: si esperabas otra cosa, vuelve a leerlo."},
	{approvals.ErrDecided, "Vuelve a pedir las aprobaciones para ver cómo quedó: no se decide dos veces."},
	{boards.ErrAlready, "No hace falta añadirlo otra vez: léelo en los ítems del tablero."},
	{boards.ErrFieldTaken, "Usa otro nombre o cambia el campo que ya está."},
	{boards.ErrOptionTaken, "Usa otro nombre o cambia la opción que ya está."},
	{community.ErrReleaseDiscussed, "Léela desde la versión, que la enlaza."},
	{conv.ErrHeldDecided, "Por la API, vuelve a pedir la cola."},
	{fragmentos.ErrStale, "Por la API, léelo otra vez y repite sobre lo de ahora."},
	{issues.ErrBlockCycle, "Quita antes la dependencia contraria."},
	{issues.ErrConverted, "Sigue en la discusión: el issue enlaza a ella."},
	{issues.ErrCrossArchived, "Desarchiva ese proyecto o relaciona otro."},
	{issues.ErrCrossLimit, "Quita alguna relación antes de añadir otra."},
	{issues.ErrDepth, "Cuélgalo de un issue más alto."},
	{issues.ErrDiscussionChanged, "Vuelve a leerla antes de repetir."},
	{issues.ErrDiscussionMoved, "Si puedes leer el destino, la de origen lleva allí."},
	{issues.ErrFilterTaken, "Usa otro nombre o borra antes el anterior."},
	{issues.ErrFromDiscussion, "Sigue en este issue."},
	{issues.ErrMilestoneDup, "Usa otro título o cambia el hito que ya está."},
	{issues.ErrNotHolder, "Mira qué tienes tomado (`jh retomar`, `my_status` o GET /api/v1/user/resume); para seguir con este, vuelve a tomarlo de la cola."},
	{issues.ErrNotConverted, "No hay nada que deshacer: vuelve a leerla."},
	{issues.ErrParentCycle, "Quita antes la relación contraria."},
	{issues.ErrQueueFull, "Espera a que se tome o se quite alguno."},
	{issues.ErrQueueLimit, "Lo que tienes tomado sale en `jh retomar`, `my_status` o GET /api/v1/user/resume; lo que no vayas a terminar, suéltalo (`jh cola soltar` o `queue_update` release)."},
	{issues.ErrQuestionClosed, "Léela: ya no hay nada que responder."},
	{issues.ErrSwarmNoteRetired, "No hace falta retirarla otra vez."},
	{issues.ErrTransferred, "Si puedes leer el destino, el de origen lleva allí."},
	{issues.ErrTypeTaken, "Usa otro nombre o cambia el tipo que ya está."},
	{issues.ErrViewTaken, "Usa otro nombre o borra antes la anterior."},
	{labels.ErrTaken, "Usa otro nombre o cambia la etiqueta que ya está."},
	{papelera.ErrGone, "Si sigue en la papelera, restaura antes aquello a lo que pertenecía."},
	{replies.ErrSharedTaken, "Usa otro título o cambia la que ya está."},
	{replies.ErrTaken, "Usa otro título o cambia la que ya tienes."},
	{revert.ErrChanged, "Por la API, pide otra con `dry_run`: true y repite con su `seen`."},
	{review.ErrNotOpen, "Vuelve a leer el cambio para ver sus reparos de ahora."},
	{secreports.ErrState, "Por la API, vuelve a leerlo y repite según su estado de ahora."},
}

// nextStep es el paso siguiente de err; «» si su texto ya lo dice o no se sabe.
func nextStep(err error) string {
	for _, s := range conflictSteps {
		if errors.Is(err, s.err) {
			return s.next
		}
	}
	return ""
}

// conflictNext es `error.details` de un 409 al que se le añade el paso siguiente.
type conflictNext struct {
	Next string `json:"next"`
}

// failConflict contesta 409 con el texto del servicio y, si hace falta, el paso siguiente.
func failConflict(w http.ResponseWriter, code string, err error) {
	if _, capped := capOf(err); capped { // además las cifras (errores_accionables.go)
		failCapped(w, http.StatusConflict, code, err)
		return
	}
	next := nextStep(err)
	if next == "" {
		fail(w, http.StatusConflict, code, err.Error())
		return
	}
	failDetails(w, http.StatusConflict, code, strings.TrimSuffix(err.Error(), ".")+". "+next, conflictNext{Next: next})
}
