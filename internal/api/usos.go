package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"jighub/internal/authz"
	"jighub/internal/codesearch"
	"jighub/internal/store"
	"jighub/internal/symbols"
	"jighub/internal/tope"
	"jighub/internal/usos"
)

// GET /api/v1/search/uses: quién usa una función o un tipo de un proyecto desde los demás proyectos que el token puede leer
// (internal/usos, docs/diseno/SIMBOLOS.md). Va bajo /search porque cruza organizaciones; el proyecto del símbolo se autoriza
// como cualquier otro. Gasta el hueco, la memoria y la cuota de una búsqueda.

type symbolUsesJSON struct {
	Symbol     symbolUsesOfJSON        `json:"symbol"`
	Note       string                  `json:"note,omitempty"` // por qué no se buscó: no se puede usar desde fuera, o no se analiza
	Projects   []symbolUsesProjectJSON `json:"projects"`
	Unsearched []codeSearchSkipJSON    `json:"unsearched"`
	Searched   int                     `json:"searched"`
	// Stopped dice por qué no se llegó a todos: time o files.
	Stopped string `json:"stopped,omitempty"`
	// Next, si no está vacío, va en `after` para seguir con los proyectos que faltan.
	Next string `json:"next,omitempty"`
}

type symbolUsesOfJSON struct {
	Org     string   `json:"org"`
	Project string   `json:"project"`
	Name    string   `json:"name"`
	Path    string   `json:"path"`
	Line    int      `json:"line"`
	Kind    string   `json:"kind,omitempty"`
	Tx      uint64   `json:"tx"`
	Package string   `json:"package,omitempty"` // lo que hay que importar
	Modules []string `json:"modules"`           // desde dónde consta que se publica
}

type symbolUsesProjectJSON struct {
	Org       string               `json:"org"`
	Project   string               `json:"project"`
	Tx        uint64               `json:"tx"`
	Files     []symbolUsesFileJSON `json:"files"`
	MoreFiles int                  `json:"more_files,omitempty"`
	Partial   bool                 `json:"partial,omitempty"`
	Pending   int                  `json:"pending,omitempty"` // archivos aún sin indexar
}

type symbolUsesFileJSON struct {
	Path string `json:"path"`
	Tx   uint64 `json:"tx"`
	// Certainty es sure (declara la dependencia e importa el módulo que publica el nombre) o possible; why dice qué falta.
	Certainty  string      `json:"certainty"`
	Imports    []usos.Line `json:"imports"`
	DeclaredIn string      `json:"declared_in,omitempty"`
	Why        []string    `json:"why,omitempty"`
	Lines      []usos.Line `json:"lines"`
	Count      int         `json:"count"`
}

var symbolUsesStops = map[string]string{usos.StopTime: "time", usos.StopFiles: "files"}

func (a *API) registerSymbolUses() {
	a.handle("GET /api/v1/search/uses", a.need(a.symbolUses))
}

func (a *API) symbolUses(w http.ResponseWriter, r *http.Request, c caller) {
	if a.t.SearchDB == nil || a.t.JD == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "La búsqueda de código no está disponible.")
		return
	}
	q := r.URL.Query()
	name := q.Get("name")
	if !symbols.ValidName(name) {
		fail(w, http.StatusBadRequest, "invalid_request", "name debe ser un identificador: letras, dígitos y guion bajo.")
		return
	}
	file, good := cleanPath(q.Get("path"))
	if !good {
		fail(w, http.StatusBadRequest, "invalid_request", msgBadPath)
		return
	}
	line, _ := strconv.Atoi(q.Get("line"))
	orgSlug, slug, _ := strings.Cut(q.Get("project"), "/")
	org, err := a.d.Q.GetOrgBySlug(r.Context(), orgSlug)
	in := usos.Query{Name: name, Path: file, Line: line, Range: codesearch.Range{Org: q.Get("org"), Project: q.Get("in"), After: q.Get("after")}}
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
	r, good = a.heavy(w, r.WithContext(ctx), min(int64(codesearch.MemoryPerSearch), tope.Heavy.Max()))
	if !good {
		return
	}
	res, err := usos.Search{Authz: a.d.Authz, Q: a.d.Q, DB: a.t.SearchDB, JD: a.t.JD}.Find(r.Context(), c.actor, in)
	codesearch.Leave(ctx)
	var many *usos.AmbiguousError
	switch {
	case errors.Is(err, usos.ErrNoDefinition):
		fail(w, http.StatusNotFound, "not_found", "No hay una definición con ese nombre ahí, en la punta del tronco.")
		return
	case errors.As(err, &many):
		var where []string
		for _, d := range many.Defs[:min(len(many.Defs), 10)] {
			where = append(where, d.Path+":"+strconv.Itoa(d.Line))
		}
		fail(w, http.StatusConflict, "ambiguous", "El nombre se define en varios archivos; di cuál con path: "+strings.Join(where, ", ")+".")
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
	okDiff(w, symbolUsesView(org.Slug, in.Project.Slug, res))
}

func symbolUsesView(org, project string, res usos.Result) symbolUsesJSON {
	out := symbolUsesJSON{
		Symbol: symbolUsesOfJSON{Org: org, Project: project, Name: res.Name, Path: res.Path, Line: res.Line, Kind: res.Kind, Tx: res.Tx,
			Package: res.Package, Modules: append([]string{}, res.Modules...)},
		Note: res.Note, Projects: []symbolUsesProjectJSON{}, Unsearched: []codeSearchSkipJSON{}, Searched: res.Searched,
		Stopped: symbolUsesStops[res.Stopped], Next: res.Next,
	}
	for _, p := range res.Projects {
		pj := symbolUsesProjectJSON{Org: p.Org, Project: p.Slug, Tx: p.Tx, Files: []symbolUsesFileJSON{}, MoreFiles: p.More, Partial: p.Partial, Pending: p.Pending}
		for _, f := range p.Files {
			certainty := "possible"
			if f.Certainty == usos.Sure {
				certainty = "sure"
			}
			pj.Files = append(pj.Files, symbolUsesFileJSON{Path: f.Path, Tx: f.Tx, Certainty: certainty, Imports: f.Imports,
				DeclaredIn: f.Declared, Why: f.Why, Lines: f.Lines, Count: f.Count})
		}
		out.Projects = append(out.Projects, pj)
	}
	for _, x := range res.Unsearched {
		out.Unsearched = append(out.Unsearched, codeSearchSkipJSON{Org: x.Org, Project: x.Slug, Reason: x.Why})
	}
	return out
}
