package api

// Repartir una propuesta grande en varias pequeñas (proposals/repartir.go): GET da los archivos con lo que pesan, para proponer
// los grupos; POST la reparte, todas o ninguna.

import (
	"net/http"
	"strconv"

	"jighub/internal/authz"
	"jighub/internal/proposals"
)

type splitFileJSON struct {
	Path    string `json:"path"`
	OldPath string `json:"old_path,omitempty"` // un renombrado va entero: vale cualquiera de las dos rutas
	Op      string `json:"op"`
	Added   int    `json:"added"`
	Removed int    `json:"removed"`
	Size    int64  `json:"size"` // bytes del archivo como quedaría
	Binary  bool   `json:"binary,omitempty"`
}

type splitFilesJSON struct {
	Version   int             `json:"version"`
	MaxGroups int             `json:"max_groups"`
	MaxChain  int             `json:"max_chain"` // cuántas caben en una cadena, con las que ya tiene debajo
	Files     []splitFileJSON `json:"files"`
}

type splitGroupIn struct {
	Title string   `json:"title"`
	Body  string   `json:"body,omitempty"`
	Paths []string `json:"paths"` // rutas de la propuesta; acabada en «/», toda la carpeta
}

type splitIn struct {
	Version int            `json:"version"` // la que miraste: si ya hay otra, no se reparte
	Chained bool           `json:"chained,omitempty"`
	Groups  []splitGroupIn `json:"groups"`
}

type splitOut struct {
	Proposal  propJSON   `json:"proposal"` // la original, como queda
	Into      []propJSON `json:"into"`
	Remaining []string   `json:"remaining"` // rutas que se quedan en la original
	Closed    bool       `json:"closed"`    // se cerró porque quedó vacía
}

func (a *API) propSplitFiles(w http.ResponseWriter, r *http.Request, c caller) {
	j, pr, good := a.propFor(w, r, c)
	if !good {
		return
	}
	files, err := a.prop.Props.SplitFiles(r.Context(), pr)
	if err != nil {
		a.failProp(w, err)
		return
	}
	out := splitFilesJSON{Version: j.Version, MaxGroups: proposals.MaxSplit, MaxChain: proposals.MaxChain, Files: []splitFileJSON{}}
	for _, f := range files {
		out.Files = append(out.Files, splitFileJSON{Path: f.Path, OldPath: f.OldPath, Op: f.Op, Added: f.Added, Removed: f.Removed, Size: f.Size, Binary: f.Binary})
	}
	ok(w, out)
}

func (a *API) propSplit(w http.ResponseWriter, r *http.Request, c caller) {
	_, pr, good := a.propFor(w, r, c)
	if !good {
		return
	}
	org, p, _, _ := a.projectFor(w, r, c)
	if !a.can(r.Context(), c, authz.ProjectPropose, p) || !a.canTouch(r, c, pr, p) {
		a.deny(w, r, c, authz.ProjectPropose, "proposal", strconv.Itoa(pr.Number))
		return
	}
	if !a.gateBlocked(w, r, c, p) {
		return
	}
	var in splitIn
	if !decodeBody(w, r, &in) {
		return
	}
	if c, p, good = a.stillMay(w, r, c, p, authz.ProjectPropose); !good { // recibir el cuerpo puede tardar
		return
	}
	if !a.canTouch(r, c, pr, p) {
		a.deny(w, r, c, authz.ProjectPropose, "proposal", strconv.Itoa(pr.Number))
		return
	}
	if in.Version <= 0 {
		failDetails(w, http.StatusUnprocessableEntity, "version_required", "Di en `version` de qué versión de la propuesta partes.", versionRequired)
		return
	}
	u, err := a.d.Q.GetUser(r.Context(), c.actor.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return
	}
	req := proposals.SplitInput{Version: in.Version, Chained: in.Chained}
	for _, g := range in.Groups {
		req.Groups = append(req.Groups, proposals.SplitGroup{Title: g.Title, Body: g.Body, Paths: g.Paths})
	}
	res, err := a.prop.Props.Split(r.Context(), p, u, pr.Number, req)
	if err != nil {
		a.failProp(w, err)
		return
	}
	base := a.projectBase(org.Slug, p.Slug)
	out := splitOut{Proposal: a.propView(base, res.Original), Into: []propJSON{}, Remaining: res.Remaining, Closed: res.Closed}
	for _, x := range res.Into {
		out.Into = append(out.Into, a.propView(base, x))
	}
	ok(w, out)
}
