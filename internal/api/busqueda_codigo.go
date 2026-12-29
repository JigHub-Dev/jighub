package api

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"jighub/internal/codesearch"
	"jighub/internal/jigd"
	"jighub/internal/mensaje"
	"jighub/internal/rls"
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
	// Hint avisa, cuando no sale nada, de un filtro que aquí no hay y qué filtros valen.
	Hint string `json:"hint,omitempty"`
}

type codeSearchProjectJSON struct {
	Org       string               `json:"org"`
	Project   string               `json:"project"`
	Tx        uint64               `json:"tx"`
	Trunk     string               `json:"trunk,omitempty"` // con ref=tronco@N
	Files     []codeSearchFileJSON `json:"files"`
	MoreFiles int                  `json:"more_files,omitempty"`
	NextSkip  int                  `json:"next_skip,omitempty"` // con proyecto:, va en `skip` para los archivos siguientes
	Cut       bool                 `json:"cut,omitempty"`       // puede haber más coincidencias
	Partial   bool                 `json:"partial,omitempty"`   // no se miró entero
}

type codeSearchFileJSON struct {
	Path    string               `json:"path"`
	Matches int                  `json:"matches"`
	Lines   []codeSearchLineJSON `json:"lines"`
	// Last es el último cambio que tocó el archivo; falta si el índice del tronco aún no lo tiene.
	Last *codeSearchLastJSON `json:"last,omitempty"`
}

type codeSearchLastJSON struct {
	Tx         uint64    `json:"tx"`
	Agent      string    `json:"agent"`
	Motive     string    `json:"motive"` // la primera línea
	At         time.Time `json:"at"`
	signedJSON           // en lo unido desde una propuesta (firma.go)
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
	a.handle("GET /api/v1/search/files", a.need(a.fileSearchAll))   // busqueda_archivos_global.go
	a.handle("GET "+projectGroup+"/files", a.need(a.fileSearch))    // busqueda_archivos.go
	a.handle("GET "+projectGroup+"/languages", a.need(a.languages)) // lenguajes_ruta.go
	a.handle("GET "+projectGroup+"/related-files", a.need(a.relatedFiles))
	a.handle("GET "+projectGroup+"/related-tests", a.need(a.relatedTests)) // pruebas_relacionadas.go
	a.handle("GET "+projectGroup+"/context", a.need(a.taskContext))        // contexto.go
	a.handle("GET "+batchPath, a.need(a.batchRead))                        // lecturas_juntas.go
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
	skip := 0
	if v := q.Get("skip"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			fail(w, http.StatusUnprocessableEntity, "invalid_query", "skip es un número de archivos, desde 0.")
			return
		}
		skip = n
	}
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
	in := codesearch.AcrossQuery{Raw: q.Get("q"), Regex: flag("regex"), Case: flag("case"), Word: flag("word"), After: q.Get("after"), SkipFiles: skip}
	raw, ref, err := codesearch.TrunkRef(in.Raw, strings.TrimSpace(q.Get("ref")))
	if err != nil {
		a.failCodeSearch(w, r, err)
		return
	}
	if in.Raw = raw; ref != "" {
		trunk, tx, good := a.searchRef(w, r, c, in.Raw, ref)
		if !good {
			return
		}
		in.At, in.Trunk = tx, trunk
	}
	res, err := codesearch.Everywhere(r.Context(), a.d.Authz, a.d.Q, a.t.SearchDB, a.t.JD, c.actor, in)
	codesearch.Leave(ctx)
	if err != nil {
		a.failCodeSearch(w, r, err)
		return
	}
	out := codeSearchView(res)
	for i := range out.Projects {
		out.Projects[i].Trunk = in.Trunk
		h := res.Hits[i].Project // codeSearchView pone uno por acierto, en su orden
		var last []*codeSearchLastJSON
		for _, f := range out.Projects[i].Files {
			if f.Last != nil {
				last = append(last, f.Last)
			}
		}
		signRows(jigd.WithTrunk(rls.WithOrg(r.Context(), h.OrgID), in.Trunk), a, h.ID, last, func(c **codeSearchLastJSON) shown {
			return shown{(*c).Tx, &(*c).Agent, &(*c).Motive, &(*c).signedJSON}
		})
	}
	if out.Matches == 0 {
		out.Hint = codesearch.ForeignFilterHint(codesearch.HintCode, r.URL.Query().Get("q"))
	}
	okDiff(w, out)
}

func (a *API) failCodeSearch(w http.ResponseWriter, r *http.Request, err error) {
	var query *codesearch.QueryError
	var syntax *codesearch.SyntaxError
	var unknown *codesearch.UnknownLangError
	switch {
	case r.Context().Err() != nil:
		fail(w, http.StatusServiceUnavailable, "server_busy", "La petición tardó demasiado.")
	case errors.As(err, &query):
		failField(w, http.StatusUnprocessableEntity, "invalid_query", strings.TrimSpace(query.Reason+" "+query.Hint), err)
	case errors.As(err, &syntax):
		failField(w, http.StatusUnprocessableEntity, "invalid_query", strings.TrimSpace(syntax.Reason+" "+syntax.Hint), err)
	case errors.As(err, &unknown):
		failField(w, http.StatusUnprocessableEntity, "invalid_query", unknown.Error(), err)
	case errors.Is(err, codesearch.ErrSlowFilter):
		fail(w, http.StatusUnprocessableEntity, "invalid_query", "Los filtros costaban demasiado: usa menos filtros o menos comodines.")
	case errors.Is(err, codesearch.ErrBusy):
		w.Header().Set("Retry-After", "5")
		fail(w, http.StatusServiceUnavailable, "server_busy", "Hay demasiadas búsquedas a la vez. Vuelve a intentarlo en unos segundos.")
	case errors.Is(err, codesearch.ErrQuota):
		failSearchTime(w, err)
	case errors.Is(err, codesearch.ErrNoSearch):
		fail(w, http.StatusServiceUnavailable, "unavailable", "La búsqueda de código no está disponible.")
	case errors.Is(err, codesearch.ErrSearch):
		slog.Warn("API: el buscador no contestó", "error", err)
		w.Header().Set("Retry-After", "5")
		fail(w, http.StatusServiceUnavailable, "server_busy", "No se pudo buscar: prueba otra vez.")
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
		p := codeSearchProjectJSON{Org: h.Org, Project: h.Project.Slug, Tx: h.Tx, Files: []codeSearchFileJSON{}, MoreFiles: h.MoreFiles, NextSkip: h.NextSkip, Cut: h.Cut, Partial: h.Partial}
		for _, f := range h.Files {
			file := codeSearchFileJSON{Path: f.Path, Matches: f.Found.Matches, Lines: []codeSearchLineJSON{}}
			if c, ok := h.Last[f.LastTx]; ok {
				file.Last = &codeSearchLastJSON{Tx: c.Tx, Agent: c.Agent, Motive: mensaje.Titulo(c.Motive), At: c.At}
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
