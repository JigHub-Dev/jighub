package api

// GET …/config-check: qué de la configuración que jighub lee del proyecto no va a funcionar como se espera, y qué hacer
// (internal/revisarconfig y, para jig.toml, lo que diga jig). No ejecuta nada.

import (
	"errors"
	"log/slog"
	"net/http"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/jigd"
	"jighub/internal/revisarconfig"
	"jighub/internal/store"
	"jighub/internal/tasks"
)

type configCheckJSON struct {
	Tx uint64 `json:"tx"`
	revisarconfig.ConfigReport
	// Skipped es lo que no se pudo mirar.
	Skipped []string `json:"skipped"`
}

func init() {
	docs["GET "+projectGroup+"/config-check"] = opDoc{Tag: tCodigo, Summary: "Revisar la configuración del proyecto", Perm: authz.ProjectRead, Resp: configCheckJSON{},
		Query: []Param{pRef},
		Desc:  "Lo que de `.jighub/`, `.editorconfig`, `CODEOWNERS` y las tareas de `jig.toml` no va a funcionar en `ref` (la punta sin él), con la ruta, la línea si la hay y qué hacer. Para los responsables de CODEOWNERS está `GET …/codeowners`."}
}

func (a *API) configCheck(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	tx, _, good := refParam(w, r)
	if !good {
		return
	}
	if a.t.JD == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta función no está disponible.")
		return
	}
	snap, held, done, good := a.fileList(w, r, p, tx)
	if !good {
		return
	}
	defer done()
	ctx := held.Context()
	tip := snap.Tx
	if tx > 0 {
		tree, err := a.t.JD.Tree(ctx, p.JigdProject, 0, "")
		if err != nil {
			a.failJD(w, err)
			return
		}
		tip = tree.Tx
	}
	out := configCheckJSON{Tx: snap.Tx, Skipped: []string{}}
	paths := make([]string, len(snap.Files))
	for i, f := range snap.Files {
		paths[i] = f.Path
	}
	unread := false
	categories, err := a.categorySlugs(r, p)
	if err != nil {
		slog.WarnContext(ctx, "api: categorías de discusiones", "proyecto", p.Slug, "error", err)
		out.Skipped = append(out.Skipped, "las categorías de discusiones no se pudieron leer ahora: vuelve a intentarlo")
	}
	out.ConfigReport = revisarconfig.Check(revisarconfig.Input{Paths: paths, Tip: tip, Categories: categories,
		Read: func(path string, max int) ([]byte, bool) {
			b, info, err := a.t.JD.ReadHead(ctx, p.JigdProject, snap.Tx, path, int64(max))
			if err != nil {
				unread = unread || !jigd.IsNotFound(err)
				return nil, false
			}
			return b, int64(len(b)) >= info.Size
		}})
	if unread {
		out.Skipped = append(out.Skipped, "algún archivo no se pudo leer ahora: vuelve a intentarlo")
	}
	a.checkTasks(r, p, &out)
	if tx == 0 { // jig solo da la política de la punta
		a.checkZones(r, p, paths, &out)
	}
	ok(w, out)
}

// categorySlugs son las categorías de discusiones del proyecto; nil si las tiene apagadas.
func (a *API) categorySlugs(r *http.Request, p store.Project) ([]string, error) {
	if !p.DiscussionsOn {
		return nil, nil
	}
	list, err := a.d.Q.ListDiscussionCategories(r.Context(), p.ID)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 { // aún sin sembrar: valen las de siempre
		list = nil
		for _, c := range community.DefaultCategories {
			list = append(list, store.DiscussionCategory{Slug: c.Slug})
		}
	}
	out := make([]string, len(list))
	for i, c := range list {
		out[i] = c.Slug
	}
	return out, nil
}

// checkZones añade las zonas protegidas que no alcanzan ningún archivo.
func (a *API) checkZones(r *http.Request, p store.Project, paths []string, out *configCheckJSON) {
	pol, err := a.t.JD.ApprovalPolicy(r.Context(), p.JigdProject)
	if err != nil {
		out.Skipped = append(out.Skipped, "las zonas protegidas (no se pudieron leer ahora)")
		return
	}
	if !pol.Enabled {
		return
	}
	for _, z := range pol.Zones {
		out.CheckZone(z.Name, z.Paths, paths)
	}
}

// checkTasks añade lo que jig y jighub dicen de las tareas de jig.toml.
func (a *API) checkTasks(r *http.Request, p store.Project, out *configCheckJSON) {
	defs, err := tasks.Load(r.Context(), a.t.JD, p.JigdProject, out.Tx)
	var je *jigd.Error
	switch {
	case err == nil:
		if len(defs.Tasks) > 0 {
			out.Saw("jig.toml")
		}
		for _, d := range defs.Tasks {
			if d.Problem != "" {
				out.Add("jig.toml", 0, "tarea «"+d.Name+"»: "+d.Problem)
			}
			if warning := d.DeployWarning(); warning != "" {
				out.Add("jig.toml", 0, "tarea «"+d.Name+"»: "+warning)
			}
		}
	case errors.Is(err, tasks.ErrNoSupport):
		out.Skipped = append(out.Skipped, "las tareas de jig.toml (este jig no las lee)")
	case errors.As(err, &je) && je.Code == "InvalidArgument" && !je.NotJig:
		out.Saw("jig.toml")
		out.Add("jig.toml", 0, "jig no pudo leerlo: "+je.Message)
	default:
		slog.WarnContext(r.Context(), "revisar configuración: no se pudieron leer las tareas", "proyecto", p.Slug, "error", err)
		out.Skipped = append(out.Skipped, "las tareas de jig.toml (no se pudieron leer ahora)")
	}
}
