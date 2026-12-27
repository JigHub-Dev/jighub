package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"jighub/internal/authz"
	"jighub/internal/codesearch"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/symbols"
	"jighub/internal/tope"
	"jighub/internal/usos"
)

// GET /api/v1/search/definition: de un nombre escrito en un archivo, su definición en otro proyecto que el token puede leer
// (internal/usos, docs/diseno/SIMBOLOS.md). Va bajo /search porque cruza organizaciones; el proyecto del archivo se autoriza
// como cualquier otro. Gasta el hueco, la memoria y la cuota de una búsqueda.

type externalDefinitionsJSON struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Line int    `json:"line,omitempty"`
	Tx   uint64 `json:"tx"`             // el @N del archivo que se miró
	Note string `json:"note,omitempty"` // por qué no se buscó
	// Definitions son las que el archivo importa; las seguras van delante.
	Definitions []externalDefinitionJSON `json:"definitions"`
	Unsearched  []codeSearchSkipJSON     `json:"unsearched"`
	Searched    int                      `json:"searched"`
	Stopped     string                   `json:"stopped,omitempty"`
	Next        string                   `json:"next,omitempty"` // va en `after` para seguir
}

type externalDefinitionJSON struct {
	Org     string `json:"org"`
	Project string `json:"project"`
	Tx      uint64 `json:"tx"` // el @N de ese proyecto que se miró
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	Lang    string `json:"lang"`
	Path    string `json:"path"`
	Line    int    `json:"line"`
	Col     int    `json:"col"`
	Scope   string `json:"scope,omitempty"`
	Sig     string `json:"sig,omitempty"`
	Package string `json:"package,omitempty"` // lo que hay que importar
	// Certainty es sure o possible; why dice qué falta para estar seguro.
	Certainty  string            `json:"certainty"`
	Why        []string          `json:"why,omitempty"`
	Imports    []usos.Line       `json:"imports"` // las importaciones del archivo preguntado
	DeclaredIn string            `json:"declared_in,omitempty"`
	LastChange *symbolChangeJSON `json:"last_change"`
}

func (a *API) registerExternalDefinitions() {
	a.handle("GET /api/v1/search/definition", a.need(a.externalDefinitions))
}

func (a *API) externalDefinitions(w http.ResponseWriter, r *http.Request, c caller) {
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
	if !good || file == "" {
		fail(w, http.StatusBadRequest, "invalid_request", "path es el archivo en el que está escrito el nombre.")
		return
	}
	tx, _, good := refParam(w, r)
	if !good {
		return
	}
	line, _ := strconv.Atoi(q.Get("line"))
	orgSlug, slug, _ := strings.Cut(q.Get("project"), "/")
	org, err := a.d.Q.GetOrgBySlug(r.Context(), orgSlug)
	in := usos.DefQuery{Name: name, Path: file, Line: line, Tx: tx, Range: codesearch.Range{Org: q.Get("org"), Project: q.Get("in"), After: q.Get("after")}}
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
	res, err := usos.Search{Authz: a.d.Authz, Q: a.d.Q, DB: a.t.SearchDB, JD: a.t.JD}.Definitions(r.Context(), c.actor, in)
	codesearch.Leave(ctx)
	switch {
	case errors.Is(err, usos.ErrNoFile):
		fail(w, http.StatusNotFound, "not_found", "Ese archivo no existe en este @N.")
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
	out := externalDefinitionsView(res)
	for i, d := range res.Found { // una definición de la respuesta por cada una hallada, en su orden
		a.signSymbols(rls.WithOrg(r.Context(), d.OrgID), d.ID, out.Definitions[i].LastChange)
	}
	okDiff(w, out)
}

func externalDefinitionsView(res usos.Definitions) externalDefinitionsJSON {
	out := externalDefinitionsJSON{Name: res.Name, Path: res.Path, Line: res.Line, Tx: res.Tx, Note: res.Note,
		Definitions: []externalDefinitionJSON{}, Unsearched: []codeSearchSkipJSON{}, Searched: res.Searched,
		Stopped: symbolUsesStops[res.Stopped], Next: res.Next}
	for _, d := range res.Found {
		certainty := "possible"
		if d.Certainty == usos.Sure {
			certainty = "sure"
		}
		out.Definitions = append(out.Definitions, externalDefinitionJSON{Org: d.Org, Project: d.Slug, Tx: d.Tx, Name: d.Def.Name,
			Kind: d.Def.Kind, Lang: d.Def.Lang, Path: d.Def.Path, Line: d.Def.Line, Col: d.Def.Col, Scope: d.Def.Scope, Sig: d.Def.Sig,
			Package: d.Package, Certainty: certainty, Why: d.Why, Imports: append([]usos.Line{}, d.Imports...), DeclaredIn: d.Declared,
			LastChange: symbolChange(d.Change)})
	}
	for _, x := range res.Unsearched {
		out.Unsearched = append(out.Unsearched, codeSearchSkipJSON{Org: x.Org, Project: x.Slug, Reason: x.Why})
	}
	return out
}
