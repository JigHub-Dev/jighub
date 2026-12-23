package api

// GET …/possible-duplicates: antes de abrir un issue o una discusión, los que ya hay con un título parecido
// (community.PossibleDuplicates).

import (
	"log/slog"
	"net/http"
	"strings"
	"unicode/utf8"

	"jighub/internal/community"
	"jighub/internal/secciones"
)

// maxDuplicateTitle es el título más largo que se compara.
const maxDuplicateTitle = 200

type duplicatesJSON struct {
	Kind string                         `json:"kind"` // issue o discussion
	Data []community.DuplicateCandidate `json:"data"`
}

func (a *API) registerDuplicates() {
	a.handle("GET "+projectGroup+"/possible-duplicates", a.any(a.possibleDuplicates))
}

func (a *API) possibleDuplicates(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	com, good := a.community(w)
	if !good {
		return
	}
	q := r.URL.Query()
	kind, section := q.Get("kind"), secciones.Issues
	switch kind {
	case "", "issue":
		kind = "issue"
	case "discussion":
		section = secciones.Discussions
	default:
		failChoice(w, http.StatusBadRequest, "invalid_request", "kind", []string{"issue", "discussion"})
		return
	}
	if secciones.Off(p, section) {
		fail(w, http.StatusNotFound, "not_found", "Este proyecto tiene esa sección apagada.")
		return
	}
	title := strings.TrimSpace(q.Get("title"))
	if title == "" || utf8.RuneCountInString(title) > maxDuplicateTitle {
		fail(w, http.StatusBadRequest, "invalid_request", "title va de 1 a 200 caracteres.")
		return
	}
	found, err := com.PossibleDuplicates(r.Context(), p, kind == "discussion", title)
	if err != nil {
		slog.ErrorContext(r.Context(), "api: posibles duplicados", "proyecto", p.ID, "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo buscar.")
		return
	}
	ok(w, duplicatesJSON{Kind: kind, Data: found})
}
