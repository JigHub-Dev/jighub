package api

// GET /api/v1/search/files: en qué proyectos hay un archivo con ese nombre (internal/codesearch/nombres_global.go). Pide sesión o
// token, como la búsqueda de código entre proyectos.

import (
	"net/http"

	"jighub/internal/authz"
	"jighub/internal/codesearch"
	"jighub/internal/tope"
)

type filesAcrossProjectJSON struct {
	Org     string          `json:"org"`
	Project string          `json:"project"`
	Tx      uint64          `json:"tx"`
	Total   int             `json:"total"`
	Files   []namedFileJSON `json:"files"`
}

type filesAcrossJSON struct {
	Projects   []filesAcrossProjectJSON `json:"projects"`
	Unsearched []codeSearchSkipJSON     `json:"unsearched"`
	Searched   int                      `json:"searched"`
	Stopped    string                   `json:"stopped,omitempty"`
	Next       string                   `json:"next,omitempty"`
}

func init() {
	docs["GET /api/v1/search/files"] = opDoc{Tag: tCodigo, Summary: "Buscar archivos por nombre en todos los proyectos", Perm: authz.ProjectRead, Resp: filesAcrossJSON{},
		Query: []Param{{Name: "q", In: "query", Type: "string", Required: true, Desc: "Palabras que debe llevar la ruta (o un patrón con `*`), `ruta:`, `archivo:`, `lenguaje:`, `org:` y `proyecto:organización/nombre`."},
			{Name: "after", In: "query", Type: "string", Desc: "Para seguir: el `next` de la respuesta anterior."}},
		Desc: "Solo proyectos que el token puede leer. De cada uno van hasta 10 archivos (100 con `proyecto:`) y cuántos cumplen; se mira la punta."}
}

func (a *API) fileSearchAll(w http.ResponseWriter, r *http.Request, c caller) {
	if a.t.JD == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "La búsqueda de archivos no está disponible.")
		return
	}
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
	res, err := codesearch.FilesEverywhere(r.Context(), a.d.Authz, a.d.Q, a.t.JD, c.actor, r.URL.Query().Get("q"), r.URL.Query().Get("after"))
	codesearch.Leave(ctx)
	if err != nil {
		a.failCodeSearch(w, r, err)
		return
	}
	out := filesAcrossJSON{Projects: []filesAcrossProjectJSON{}, Unsearched: []codeSearchSkipJSON{}, Searched: res.Searched,
		Stopped: codeSearchStops[res.Stopped], Next: res.Next}
	for _, h := range res.Hits {
		p := filesAcrossProjectJSON{Org: h.Org, Project: h.Project.Slug, Tx: h.Tx, Total: h.Total, Files: []namedFileJSON{}}
		for _, f := range h.Files {
			p.Files = append(p.Files, namedFileJSON{Path: f.Path, Size: f.Size, LastTx: f.LastTx})
		}
		out.Projects = append(out.Projects, p)
	}
	for _, x := range res.Unsearched {
		out.Unsearched = append(out.Unsearched, codeSearchSkipJSON{Org: x.Org, Project: x.Project.Slug, Reason: x.Why})
	}
	ok(w, out)
}
