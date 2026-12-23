package api

// Un nivel de la jerarquía de llamadas de una función y el texto de una sola definición (internal/symbols). Mismos permisos,
// memoria y freno que las demás rutas /symbols: el permiso se decide antes de preguntar a jig.

import (
	"context"
	"log/slog"
	"net/http"

	"jighub/internal/jigd"
	"jighub/internal/symbols"
)

type symbolSiteJSON struct {
	Line int    `json:"line"`
	Col  int    `json:"col"`
	Text string `json:"text"`
}

type symbolCallJSON struct {
	// En quién llama, la definición que contiene las llamadas; `name` vacío es código fuera de una función.
	symbolJSON
	Others    []symbolJSON     `json:"others,omitempty"`
	Certainty string           `json:"certainty"` // sure | possible
	Why       string           `json:"why,omitempty"`
	Count     int              `json:"count"`
	Sites     []symbolSiteJSON `json:"sites"`
}

type symbolCallsJSON struct {
	Trunk      string           `json:"trunk,omitempty"`
	Name       string           `json:"name"`
	Tx         uint64           `json:"tx"`
	Direction  string           `json:"direction"` // callers | callees
	Symbol     *symbolJSON      `json:"symbol"`
	Candidates []symbolJSON     `json:"candidates"`
	Calls      []symbolCallJSON `json:"calls"`
	// Outside son, preguntando a qué llama, los nombres sin definición en el proyecto.
	Outside    []string         `json:"outside,omitempty"`
	More       bool             `json:"more"`
	Partial    bool             `json:"partial,omitempty"`
	Index      symbols.Coverage `json:"index"`
	Incomplete bool             `json:"incomplete,omitempty"`
}

type symbolSourceMatchJSON struct {
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Scope     string `json:"scope,omitempty"`
	Sig       string `json:"sig,omitempty"`
	Line      int    `json:"line"`
	StartLine int    `json:"start_line"`
	EndLine   int    `json:"end_line"`
	Text      string `json:"text"`
	Truncated bool   `json:"truncated,omitempty"`
}

type symbolSourceJSON struct {
	Trunk   string                  `json:"trunk,omitempty"`
	Path    string                  `json:"path"`
	Tx      uint64                  `json:"tx"`
	Lang    string                  `json:"lang"`
	Name    string                  `json:"name"`
	Matches []symbolSourceMatchJSON `json:"matches"`
	More    bool                    `json:"more"`
}

func (a *API) registerSymbolCalls() {
	b := "/api/v1/projects/{org}/{project}"
	a.handle("GET "+b+"/symbols/calls", a.any(a.symbolCalls))
	a.handle("GET "+b+"/symbols/source", a.any(a.symbolSource))
}

func (a *API) symbolCalls(w http.ResponseWriter, r *http.Request, c caller) {
	q := r.URL.Query()
	name := q.Get("name")
	if !symbols.ValidName(name) {
		fail(w, http.StatusBadRequest, "invalid_request", "name debe ser un identificador: letras, dígitos y guion bajo.")
		return
	}
	from, good := cleanPath(q.Get("path"))
	if !good {
		fail(w, http.StatusBadRequest, "invalid_request", msgBadPath)
		return
	}
	direction := q.Get("direction")
	switch direction {
	case "":
		direction = "callers"
	case "callers", "callees":
	default:
		fail(w, http.StatusBadRequest, "invalid_request", "direction es callers (quién la llama) o callees (a qué llama).")
		return
	}
	query := symbols.CallQuery{Name: name, Path: from, Line: symbolLine(r), Callees: direction == "callees"}
	out := symbolCallsJSON{Name: name, Direction: direction, Candidates: []symbolJSON{}, Calls: []symbolCallJSON{}}
	var source symbols.CallSource
	var fixed bool
	if t := symbolTrunkName(r); t != "" {
		s, r2, done, good := a.symbolTrunkAt(w, r, c, t)
		if !good {
			return
		}
		r = r2
		defer done()
		ix, good := a.symbolTrunkIndex(w, r.Context(), c, s)
		if !good {
			return
		}
		source, fixed = a.symbolService().TrunkCallSource(s.p, ix), s.fixed
		out.Trunk, out.Tx, out.Index, out.Incomplete = s.trunk, s.tx, ix.Cover, ix.Partial
		a.writeSymbolCalls(w, r, c, source, query, out, func() {
			if fixed {
				immutable(w, s.p)
			}
		})
		return
	}
	s, r, done, good := a.symbolAt(w, r, c)
	if !good {
		return
	}
	defer done()
	out.Tx, out.Incomplete, out.Index = s.tx, s.incomplete, a.symbolIndex(r.Context(), s)
	complete := !s.incomplete && out.Index.Missing == 0 && out.Index.Over == 0
	a.writeSymbolCalls(w, r, c, a.symbolService().CallSource(s.p, s.tx, complete), query, out, func() {
		if s.fixed && complete {
			immutable(w, s.p)
		}
	})
}

func (a *API) writeSymbolCalls(w http.ResponseWriter, r *http.Request, c caller, source symbols.CallSource, query symbols.CallQuery,
	out symbolCallsJSON, keep func()) {
	ctx, cancel := symbolBudget(r.Context(), c)
	defer cancel()
	graph, err := symbols.Calls(ctx, source, query)
	if err != nil {
		slog.WarnContext(ctx, "api: no se pudo armar la jerarquía de llamadas", "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer el índice de símbolos.")
		return
	}
	out.More, out.Partial, out.Outside = graph.More, graph.Partial, graph.Outside
	if graph.Target != nil {
		t := symbolOf(*graph.Target)
		out.Symbol = &t
	}
	for _, d := range graph.Candidates {
		out.Candidates = append(out.Candidates, symbolOf(d))
	}
	for _, e := range graph.Entries {
		x := symbolCallJSON{symbolJSON: symbolOf(e.Def), Certainty: e.Certainty, Why: e.Why, Count: e.Count, Sites: []symbolSiteJSON{}}
		for _, d := range e.Others {
			x.Others = append(x.Others, symbolOf(d))
		}
		for _, s := range e.Sites {
			x.Sites = append(x.Sites, symbolSiteJSON{Line: s.Line, Col: s.Col, Text: s.Text})
		}
		out.Calls = append(out.Calls, x)
	}
	if !graph.Partial {
		keep()
	}
	ok(w, out)
}

func (a *API) symbolSource(w http.ResponseWriter, r *http.Request, c caller) {
	q := r.URL.Query()
	rel, good := cleanPath(q.Get("path"))
	if !good || rel == "" {
		fail(w, http.StatusBadRequest, "invalid_request", "Falta path (la ruta de un archivo).")
		return
	}
	name := q.Get("name")
	if scope, base := symbols.SplitName(name); !symbols.ValidName(base) || scope != "" && !symbols.ValidName(scope) {
		fail(w, http.StatusBadRequest, "invalid_request", "name es el nombre de una función o un tipo, con o sin `Tipo.` delante.")
		return
	}
	out := symbolSourceJSON{Path: rel, Name: name, Lang: symbols.LangOf(rel), Matches: []symbolSourceMatchJSON{}}
	var project, trunk string
	var fixed bool
	var keep func()
	var done func()
	if t := symbolTrunkName(r); t != "" {
		s, r2, release, good := a.symbolTrunkAt(w, r, c, t)
		if !good {
			return
		}
		r, done = r2, release
		project, trunk, out.Tx, out.Trunk, fixed = s.p.JigdProject, s.trunk, s.tx, s.trunk, s.fixed
		keep = func() { immutable(w, s.p) }
	} else {
		s, r2, release, good := a.symbolAt(w, r, c)
		if !good {
			return
		}
		r, done = r2, release
		project, out.Tx, fixed = s.p.JigdProject, s.tx, s.fixed
		keep = func() { immutable(w, s.p) }
	}
	defer done()
	if out.Lang == "" {
		fail(w, http.StatusUnprocessableEntity, "unsupported", "Todavía no se entiende el lenguaje de ese archivo.")
		return
	}
	ctx, cancel := symbolBudget(r.Context(), c)
	defer cancel()
	if trunk != "" {
		ctx = jigd.WithTrunk(ctx, trunk)
	}
	data, ok2 := a.symbolFile(w, ctx, project, out.Tx, rel)
	if !ok2 {
		return
	}
	found, more := symbols.Sources(out.Lang, data, name, symbolLine(r))
	if len(found) == 0 {
		fail(w, http.StatusNotFound, "not_found", "Ese archivo no define eso en este @N. Mira su esquema (symbols/outline).")
		return
	}
	out.More = more
	for _, x := range found {
		out.Matches = append(out.Matches, symbolSourceMatchJSON{Name: x.Name, Kind: x.Kind, Scope: x.Scope, Sig: x.Sig, Line: x.Line,
			StartLine: x.Start, EndLine: x.End, Text: x.Text, Truncated: x.Cut})
	}
	if fixed {
		keep()
	}
	ok(w, out)
}

// symbolFile lee un archivo de código de @tx. Con falso ya contestó.
func (a *API) symbolFile(w http.ResponseWriter, ctx context.Context, project string, tx uint64, rel string) ([]byte, bool) {
	info, err := a.t.JD.Cat(ctx, project, tx, rel)
	switch {
	case jigd.IsNotFound(err) || err == nil && info.Kind == "dir":
		fail(w, http.StatusNotFound, "not_found", "Ese archivo no existe en este @N."+findFileHint)
		return nil, false
	case err != nil:
		a.failJD(w, err)
		return nil, false
	case info.Size > symbols.MaxBytes:
		fail(w, http.StatusUnprocessableEntity, "too_large", "El archivo pesa más de 1 MiB: léelo por tramos.")
		return nil, false
	}
	data, _, err := a.t.JD.ReadFile(ctx, project, tx, rel, symbols.MaxBytes)
	if err != nil {
		a.failJD(w, err)
		return nil, false
	}
	return data, true
}
