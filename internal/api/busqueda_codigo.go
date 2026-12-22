package api

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"jighub/internal/codesearch"
	"jighub/internal/tope"
)

// GET /api/v1/search/code: la búsqueda de texto en el código de todos los proyectos que el token puede leer
// (internal/codesearch/global.go, docs/diseno/BUSQUEDA-ENTRE-PROYECTOS.md). La misma que `/buscar/codigo` en la web: el mismo
// hueco, la misma memoria y la misma cuota que la búsqueda de un proyecto.

// codeSearchText es lo más que pesan las líneas de una respuesta.
const codeSearchText = 2 << 20

type codeSearchJSON struct {
	Projects   []codeSearchProjectJSON `json:"projects"`
	Unsearched []codeSearchSkipJSON    `json:"unsearched"`
	Searched   int                     `json:"searched"` // proyectos en los que se buscó, en esta petición
	Matches    int                     `json:"matches"`  // líneas coincidentes en ellos
	// Stopped dice por qué no se llegó a todos: time, lines, busy o quota.
	Stopped string `json:"stopped,omitempty"`
	// Next, si no está vacío, va en `after` para seguir con los proyectos que faltan.
	Next string `json:"next,omitempty"`
	// Truncated: algunas líneas no caben en la respuesta.
	Truncated bool `json:"truncated,omitempty"`
}

type codeSearchProjectJSON struct {
	Org       string               `json:"org"`
	Project   string               `json:"project"`
	Tx        uint64               `json:"tx"`
	Files     []codeSearchFileJSON `json:"files"`
	MoreFiles int                  `json:"more_files,omitempty"`
	Cut       bool                 `json:"cut,omitempty"`     // puede haber más coincidencias
	Partial   bool                 `json:"partial,omitempty"` // no se miró entero
}

type codeSearchFileJSON struct {
	Path    string               `json:"path"`
	Matches int                  `json:"matches"`
	Lines   []codeSearchLineJSON `json:"lines"`
	// Last es el último cambio que tocó el archivo; falta si el índice del tronco aún no lo tiene.
	Last *codeSearchLastJSON `json:"last,omitempty"`
}

type codeSearchLastJSON struct {
	Tx     uint64    `json:"tx"`
	Agent  string    `json:"agent"`
	Motive string    `json:"motive"` // la primera línea
	At     time.Time `json:"at"`
}

type codeSearchLineJSON struct {
	Line    int    `json:"line"`
	Text    string `json:"text"`
	Match   bool   `json:"match,omitempty"`
	Clipped bool   `json:"clipped,omitempty"`
}

type codeSearchSkipJSON struct {
	Org     string `json:"org"`
	Project string `json:"project"`
	Reason  string `json:"reason"`
}

var codeSearchStops = map[string]string{
	codesearch.StopTime: "time", codesearch.StopLines: "lines", codesearch.StopBusy: "busy", codesearch.StopQuota: "quota",
}

func (a *API) registerCodeSearch() {
	a.handle("GET /api/v1/search/code", a.need(a.codeSearch))
}

func (a *API) codeSearch(w http.ResponseWriter, r *http.Request, c caller) {
	if a.t.SearchDB == nil || a.t.JD == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "La búsqueda de código no está disponible.")
		return
	}
	q := r.URL.Query()
	if strings.TrimSpace(q.Get("q")) == "" {
		fail(w, http.StatusUnprocessableEntity, "invalid_query", "Falta q, el texto que buscar.")
		return
	}
	flag := func(name string) bool { v, _ := strconv.ParseBool(q.Get(name)); return v }
	// El hueco antes que la memoria, como en la web.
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
	res, err := codesearch.Everywhere(r.Context(), a.d.Authz, a.d.Q, a.t.SearchDB, a.t.JD, c.actor,
		codesearch.AcrossQuery{Raw: q.Get("q"), Regex: flag("regex"), Case: flag("case"), Word: flag("word"), After: q.Get("after")})
	codesearch.Leave(ctx)
	if err != nil {
		a.failCodeSearch(w, r, err)
		return
	}
	if a.t.IndexText != nil {
		for _, x := range res.Unsearched {
			if x.NoIndex { // la siguiente búsqueda ya lo mira
				a.t.IndexText(r.Context(), x.Project)
			}
		}
	}
	okDiff(w, codeSearchView(res))
}

func (a *API) failCodeSearch(w http.ResponseWriter, r *http.Request, err error) {
	var query *codesearch.QueryError
	var syntax *codesearch.SyntaxError
	var unknown *codesearch.UnknownLangError
	switch {
	case r.Context().Err() != nil:
		fail(w, http.StatusServiceUnavailable, "server_busy", "La petición tardó demasiado.")
	case errors.As(err, &query):
		fail(w, http.StatusUnprocessableEntity, "invalid_query", strings.TrimSpace(query.Reason+" "+query.Hint))
	case errors.As(err, &syntax):
		fail(w, http.StatusUnprocessableEntity, "invalid_query", strings.TrimSpace(syntax.Reason+" "+syntax.Hint))
	case errors.As(err, &unknown):
		fail(w, http.StatusUnprocessableEntity, "invalid_query", unknown.Error())
	case errors.Is(err, codesearch.ErrBusy):
		w.Header().Set("Retry-After", "5")
		fail(w, http.StatusServiceUnavailable, "server_busy", "Hay demasiadas búsquedas a la vez. Vuelve a intentarlo en unos segundos.")
	case errors.Is(err, codesearch.ErrQuota):
		tope.SetRetryAfter(w.Header(), tope.RetryIn(err))
		fail(w, http.StatusTooManyRequests, "rate_limited", "Gastaste tu tiempo de búsqueda de este minuto. "+codesearch.QuotaHint(err))
	default:
		slog.Error("API: no se pudo buscar en el código", "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo buscar.")
	}
}

func codeSearchView(res codesearch.Across) codeSearchJSON {
	out := codeSearchJSON{Projects: []codeSearchProjectJSON{}, Unsearched: []codeSearchSkipJSON{}, Searched: res.Searched,
		Matches: res.Lines, Stopped: codeSearchStops[res.Stopped], Next: res.Next}
	room := codeSearchText
	for _, h := range res.Hits {
		p := codeSearchProjectJSON{Org: h.Org, Project: h.Project.Slug, Tx: h.Tx, Files: []codeSearchFileJSON{}, MoreFiles: h.MoreFiles, Cut: h.Cut, Partial: h.Partial}
		for _, f := range h.Files {
			file := codeSearchFileJSON{Path: f.Path, Matches: f.Found.Matches, Lines: []codeSearchLineJSON{}}
			if c, ok := h.Last[f.LastTx]; ok {
				file.Last = &codeSearchLastJSON{Tx: c.Tx, Agent: c.Agent, Motive: c.Motive, At: c.At}
			}
			for _, block := range f.Found.Blocks {
				for _, l := range block {
					if len(l.Text) > room {
						out.Truncated = true
						continue
					}
					room -= len(l.Text)
					file.Lines = append(file.Lines, codeSearchLineJSON{Line: l.N, Text: l.Text, Match: l.Hit, Clipped: l.Cut})
				}
			}
			p.Files = append(p.Files, file)
		}
		out.Projects = append(out.Projects, p)
	}
	for _, x := range res.Unsearched {
		out.Unsearched = append(out.Unsearched, codeSearchSkipJSON{Org: x.Org, Project: x.Project.Slug, Reason: x.Why})
	}
	return out
}
