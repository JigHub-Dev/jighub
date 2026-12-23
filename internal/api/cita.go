package api

// La cita de un proyecto, de su CITATION.cff.

import (
	"net/http"

	"jighub/internal/authz"
	"jighub/internal/community"
)

type citationJSON struct {
	Path   string `json:"path"`
	Text   string `json:"text"`
	BibTeX string `json:"bibtex"`
}

func (a *API) registerCitation() {
	a.handle("GET /api/v1/projects/{org}/{project}/citation", a.any(a.citation))
	a.handle("GET /api/v1/projects/{org}/{project}/relations", a.any(a.authorRelations)) // relacion_autor.go
}

func init() {
	docs["GET "+projectGroup+"/citation"] = opDoc{Tag: tCodigo, Summary: "Cómo citar un proyecto", Public: true, Perm: authz.ProjectRead, Resp: citationJSON{},
		Desc: "Cita en texto y BibTeX a partir del CITATION.cff de la raíz. 404 si no lo tiene; 422 si no se puede leer."}
}

func (a *API) citation(w http.ResponseWriter, r *http.Request, c caller) {
	com, good := a.community(w)
	if !good {
		return
	}
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if r, good = a.heavy(w, r, readMemory); !good {
		return
	}
	root, err := com.RootFiles(r.Context(), p.ID)
	if err != nil {
		a.failCommunity(w, err)
		return
	}
	file, found := root[community.CitationFile]
	if !found {
		fail(w, http.StatusNotFound, "not_found", "El proyecto no tiene CITATION.cff en la raíz.")
		return
	}
	cite, err := community.ParseCitation([]byte(a.contribText(r.Context(), p, file)))
	if err != nil {
		fail(w, http.StatusUnprocessableEntity, "invalid_file", err.Error())
		return
	}
	ok(w, citationJSON{Path: file, Text: cite.Text(), BibTeX: cite.BibTeX()})
}
