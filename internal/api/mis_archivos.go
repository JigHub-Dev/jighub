package api

// Los archivos de un cambio o de una propuesta de los que responde quien llama, según CODEOWNERS.
//
//	GET …/changes/{tx}/my-files
//	GET …/proposals/{number}/my-files

import (
	"net/http"

	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

type myFilesJSON struct {
	Codeowners bool     `json:"has_codeowners"`
	Unread     string   `json:"unread_reason,omitempty"`
	Files      []string `json:"files"`
	Total      int      `json:"total"` // archivos que toca, sean tuyos o no
}

func init() {
	docs["GET "+projectGroup+"/proposals/{number}/my-files"] = opDoc{Tag: tProps, Summary: "Los archivos de la propuesta de los que respondes", Perm: authz.ProjectRead, Resp: myFilesJSON{},
		Desc: "Según el `CODEOWNERS` de la base de la versión actual: los que te nombran a ti (también con un nombre de antes) o a un equipo tuyo."}
	docs["GET "+projectGroup+"/changes/{tx}/my-files"] = opDoc{Tag: tTronco, Summary: "Los archivos de un cambio de los que respondes", Perm: authz.ProjectRead, Resp: myFilesJSON{},
		Desc: "Según el `CODEOWNERS` de ese `@N`: los que te nombran a ti (también con un nombre de antes) o a un equipo tuyo."}
}

func (a *API) myFiles(w http.ResponseWriter, r *http.Request, c caller, p store.Project, tx uint64, files []proposals.Change) {
	owned, err := a.prop.Props.OwnedPaths(r.Context(), p, tx, c.actor.ID, files)
	if err != nil {
		a.failProp(w, err)
		return
	}
	out := myFilesJSON{Codeowners: owned.HasFile, Unread: owned.Unread, Files: []string{}, Total: len(files)}
	out.Files = append(out.Files, owned.Paths...)
	ok(w, out)
}

func (a *API) propMyFiles(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	pr, good := a.analysisProposal(w, r, p)
	if !good {
		return
	}
	files, err := a.prop.Props.Files(r.Context(), pr, pr.Rev)
	if err != nil {
		a.failProp(w, err)
		return
	}
	a.myFiles(w, r.WithContext(jigd.WithTrunk(r.Context(), pr.Trunk)), c, p, pr.BaseTx, files)
}

func (a *API) changeMyFiles(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	tx, good := txParam(w, r)
	if !good {
		return
	}
	if a.prop.Props == nil || a.t.JD == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta función no está disponible.")
		return
	}
	if r, good = a.heavy(w, r, listMemory); !good {
		return
	}
	d, err := a.t.JD.DiffStat(r.Context(), p.JigdProject, tx)
	if err != nil {
		a.failJD(w, err)
		return
	}
	files := make([]proposals.Change, 0, len(d.Files))
	for _, f := range d.Files {
		files = append(files, proposals.Change{Path: f.Path, OldPath: f.OldPath})
	}
	a.myFiles(w, r, c, p, tx, files)
}
