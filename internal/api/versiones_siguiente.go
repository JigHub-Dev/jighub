package api

// El número que se propone para la siguiente versión (internal/releases/siguiente.go). No guarda nada.

import (
	"net/http"
	"strconv"
	"strings"

	"jighub/internal/campoerr"
	"jighub/internal/releases"
)

type relNextJSON = releases.NextVersion

func (a *API) relNext(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good || !a.needLand(w, r, c, p, "project", p.ID.String()) {
		return
	}
	var tx uint64
	if v := strings.TrimPrefix(strings.TrimSpace(r.URL.Query().Get("tx")), "@"); v != "" {
		var err error
		if tx, err = strconv.ParseUint(v, 10, 63); err != nil {
			failDetails(w, http.StatusUnprocessableEntity, "invalid", "`tx` es el número de un cambio.", campoerr.Dato{Field: "tx", Min: 1})
			return
		}
	}
	ctx := r.Context()
	ps, err := a.rel.Principal(ctx, p)
	if err != nil {
		a.failJD(w, err)
		return
	}
	a.rel.Refresh(ctx, p, ps.Tip)
	next, err := a.rel.Rels.SuggestVersion(ctx, p, releases.NotesRequest{Tx: tx, Trunk: r.URL.Query().Get("trunk"), Tip: ps.Tip})
	if err != nil {
		a.failRel(w, err)
		return
	}
	ok(w, next)
}
