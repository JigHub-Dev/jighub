package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"jighub/internal/authz"
	"jighub/internal/codesearch"
	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/symbols"
	"jighub/internal/tope"
	"jighub/internal/usos"
)

// GET /api/v1/search/impact: quién usa, en otros proyectos que el token puede leer, lo que un @N o una propuesta quita, mueve
// o cambia (internal/usos, docs/diseno/SIMBOLOS.md). Va bajo /search porque cruza organizaciones; el proyecto del cambio se
// autoriza como cualquier otro. Gasta el hueco, la memoria y la cuota de una búsqueda.

type impactJSON struct {
	Change   uint64 `json:"change,omitempty"`
	Proposal int    `json:"proposal,omitempty"`
	Note     string `json:"note,omitempty"` // por qué no se buscó
	// Symbols son las definiciones tocadas que se buscaron, con o sin usos; delante las que alguien usa.
	Symbols []impactSymbolJSON `json:"symbols"`
	// Over son definiciones tocadas que no se buscaron, y Omitted archivos del cambio que no se compararon.
	Over       int                  `json:"over,omitempty"`
	Omitted    int                  `json:"omitted,omitempty"`
	Unsearched []codeSearchSkipJSON `json:"unsearched"`
	Searched   int                  `json:"searched"`
	Stopped    string               `json:"stopped,omitempty"`
	Next       string               `json:"next,omitempty"`
}

type impactSymbolJSON struct {
	Name  string `json:"name"`
	Kind  string `json:"kind"`
	Scope string `json:"scope,omitempty"`
	Path  string `json:"path"`
	Line  int    `json:"line"` // en la versión de antes del cambio
	// What es removed, moved, signature o changed.
	What     string                  `json:"what"`
	Sig      string                  `json:"sig,omitempty"`
	NewSig   string                  `json:"new_sig,omitempty"`
	MovedTo  string                  `json:"moved_to,omitempty"`
	Package  string                  `json:"package,omitempty"`
	Projects []symbolUsesProjectJSON `json:"projects"`
}

var impactWhats = map[string]string{usos.TouchRemoved: "removed", usos.TouchMoved: "moved", usos.TouchSignature: "signature", usos.TouchBody: "changed"}

func (a *API) registerImpact() {
	a.handle("GET /api/v1/search/impact", a.need(a.impact))
}

func (a *API) impact(w http.ResponseWriter, r *http.Request, c caller) {
	if a.t.SearchDB == nil || a.t.JD == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "La búsqueda de código no está disponible.")
		return
	}
	q := r.URL.Query()
	var change uint64
	var number int
	if raw := strings.TrimPrefix(q.Get("change"), "@"); raw != "" {
		n, err := strconv.ParseUint(raw, 10, 63)
		if err != nil || n == 0 {
			fail(w, http.StatusBadRequest, "invalid_request", "change es un número de cambio (12 o @12).")
			return
		}
		change = n
	}
	if raw := q.Get("proposal"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			fail(w, http.StatusBadRequest, "invalid_request", "proposal es el número de una propuesta.")
			return
		}
		number = n
	}
	if (change == 0) == (number == 0) {
		fail(w, http.StatusBadRequest, "invalid_request", "Di change o proposal, uno solo.")
		return
	}
	orgSlug, slug, _ := strings.Cut(q.Get("project"), "/")
	org, err := a.d.Q.GetOrgBySlug(r.Context(), orgSlug)
	in := usos.ImpactQuery{Change: change, Range: codesearch.Range{Org: q.Get("org"), Project: q.Get("in"), After: q.Get("after")}}
	if err == nil {
		in.Project, err = a.d.Q.GetProject(r.Context(), store.GetProjectParams{OrgID: org.ID, Slug: slug})
	}
	if sinLeer(w, r, err) {
		return
	}
	if err != nil || !a.d.Authz.Can(r.Context(), c.actor, authz.ProjectRead, authz.ProjectRes(in.Project)) {
		fail(w, http.StatusNotFound, "not_found", "No existe ese proyecto o no tienes acceso.")
		return
	}
	// El hueco antes que la memoria, como en la búsqueda de texto.
	ctx := codesearch.Enter(r.Context())
	defer codesearch.Leave(ctx)
	if err := codesearch.Refused(ctx); err != nil {
		a.failCodeSearch(w, r, err)
		return
	}
	r, good := a.heavy(w, r.WithContext(ctx), min(int64(codesearch.MemoryPerSearch), tope.Heavy.Max()))
	if !good {
		return
	}
	if number > 0 {
		if in, err = a.impactProposal(r.Context(), in, number); err != nil {
			a.failProp(w, err)
			return
		}
	}
	res, err := usos.Search{Authz: a.d.Authz, Q: a.d.Q, DB: a.t.SearchDB, JD: a.t.JD}.Impact(r.Context(), c.actor, in)
	codesearch.Leave(ctx)
	switch {
	case errors.Is(err, usos.ErrNoChange):
		fail(w, http.StatusNotFound, "not_found", "Ese @N no está en el índice del proyecto.")
		return
	case err != nil:
		a.failCodeSearch(w, r, err)
		return
	}
	if a.t.IndexSymbols != nil {
		for _, x := range res.Index {
			a.t.IndexSymbols(r.Context(), x.ID, x.Tx)
		}
	}
	out := impactView(res)
	out.Proposal = number
	okDiff(w, out)
}

// impactProposal pone en la consulta los archivos de una propuesta, antes y después.
func (a *API) impactProposal(ctx context.Context, in usos.ImpactQuery, number int) (usos.ImpactQuery, error) {
	if a.prop.Props == nil {
		return in, proposals.ErrNotFound
	}
	pr, err := a.prop.Props.Get(ctx, in.Project, number)
	if err != nil {
		return in, err
	}
	base, sides, omitted, err := a.prop.Props.Sides(ctx, in.Project, pr, func(p string) bool { return symbols.LangOf(p) != "" },
		usos.MaxEditedFiles, symbols.MaxBytes, usos.MaxEditedBytes)
	if err != nil {
		return in, err
	}
	in.Base, in.Omitted = base, omitted
	for _, s := range sides {
		in.Files = append(in.Files, usos.Edited{Path: s.Path, Old: s.Before, New: s.After})
	}
	return in, nil
}

func impactView(res usos.Impact) impactJSON {
	out := impactJSON{Change: res.Change, Note: res.Note, Symbols: []impactSymbolJSON{}, Over: res.Over, Omitted: res.Omitted,
		Unsearched: []codeSearchSkipJSON{}, Searched: res.Searched, Stopped: symbolUsesStops[res.Stopped], Next: res.Next}
	for _, s := range res.Symbols {
		// Los archivos salen como en search/uses.
		uses := symbolUsesView("", "", usos.Result{Projects: s.Projects})
		out.Symbols = append(out.Symbols, impactSymbolJSON{Name: s.Name, Kind: s.Kind, Scope: s.Scope, Path: s.Path, Line: s.Line,
			What: impactWhats[s.What], Sig: s.Sig, NewSig: s.NewSig, MovedTo: s.MovedTo, Package: s.Package, Projects: uses.Projects})
	}
	for _, x := range res.Unsearched {
		out.Unsearched = append(out.Unsearched, codeSearchSkipJSON{Org: x.Org, Project: x.Slug, Reason: x.Why})
	}
	return out
}
