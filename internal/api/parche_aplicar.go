package api

// `patch` en POST …/commits: aplicar un parche (un diff unificado) como un solo cambio, o como propuesta para quien no entra
// directo. El parche se resuelve a archivos (escritura.FromPatch) y sigue por donde todo envío: permisos, horarios, zonas
// protegidas, claves y choque. Con `dry_run` solo dice qué cambiaría. Es contenido ajeno.

import (
	"errors"
	"net/http"

	"jighub/internal/escritura"
	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/tope"
)

// commitPreview es cómo quedaría un archivo del parche.
type commitPreview struct {
	Path    string `json:"path"`
	OldPath string `json:"old_path,omitempty"`
	Op      string `json:"op"`
	Added   int    `json:"added"`
	Removed int    `json:"removed"`
	Binary  bool   `json:"binary,omitempty"`
	Diff    string `json:"diff,omitempty"`
}

// patchRequest resuelve in.Patch. Deja en in los archivos que toca (para los avisos) y en base_tx el @N en el que encajó.
// Ya se decidió que quien llama puede entrar (direct) o proponer.
func (a *API) patchRequest(w http.ResponseWriter, r *http.Request, c caller, p store.Project, svc escritura.Service, in *commitIn, direct bool) (escritura.Request, []commitPreview, bool) {
	var none escritura.Request
	if len(in.Files) > 0 {
		fail(w, http.StatusUnprocessableEntity, "invalid", "Manda patch o files, no los dos. No se escribió nada.")
		return none, nil, false
	}
	if svc.Props == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta instalación no puede aplicar parches ahora mismo.")
		return none, nil, false
	}
	pd, err := svc.FromPatch(r.Context(), p, in.Patch, in.BaseTx, in.AllowSecrets)
	if err != nil {
		var no *escritura.Refusal
		var mem *tope.MemoryError
		switch {
		case errors.As(err, &no):
			a.failCommit(w, r, c, p, in.BaseTx, direct, err)
		case proposals.IsUserError(err) || errors.As(err, &mem):
			a.failProp(w, err)
		default:
			a.failJD(w, err)
		}
		return none, nil, false
	}
	in.BaseTx = pd.Base
	in.Files = make(commitFiles, len(pd.Changes))
	for i, ch := range pd.Changes {
		in.Files[i] = commitFileIn{Path: ch.Path, Delete: ch.Delete}
	}
	var preview []commitPreview
	if in.DryRun {
		for _, f := range pd.Files {
			preview = append(preview, commitPreview{Path: f.Path, OldPath: f.OldPath, Op: f.Op, Added: f.Added, Removed: f.Removed, Binary: f.Binary, Diff: f.Diff})
		}
	}
	return pd.Request(in.Patch, in.Motive, in.Notes), preview, true
}

// patchPreview contesta un `dry_run`: qué cambiaría, por dónde entraría, qué chocaría y, a los miembros, qué zonas lo
// retendrían.
func (a *API) patchPreview(w http.ResponseWriter, r *http.Request, c caller, p store.Project, svc escritura.Service, req escritura.Request, preview []commitPreview, direct bool) {
	ctx := r.Context()
	clashes, _, err := svc.Stale(ctx, p.JigdProject, req)
	if err != nil {
		a.failCommit(w, r, c, p, req.Base, direct, err)
		return
	}
	out := commitOut{BaseTx: req.Base, Files: len(req.Changes), DryRun: true, Via: "proposal", Preview: preview, Clashes: clashesJSON(clashes)}
	if direct {
		out.Via = "land"
	}
	if a.member(ctx, c, p) {
		out.Zones = a.patchZones(r, p, req)
	}
	writeCommit(w, http.StatusOK, out)
}

// patchZones son las zonas protegidas que tocan los cambios; lo que no se pueda saber no sale (lo decide jig al entrar).
func (a *API) patchZones(r *http.Request, p store.Project, req escritura.Request) []string {
	ctx := r.Context()
	pol, err := a.t.JD.ApprovalPolicy(ctx, p.JigdProject)
	if err != nil || !pol.Enabled || len(pol.Zones) == 0 {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	for _, ch := range req.Changes {
		zf, err := a.t.JD.ZoneFor(ctx, p.JigdProject, ch.Path)
		if err != nil {
			break
		}
		if !zf.Held {
			continue
		}
		for _, z := range zf.Zones {
			if !seen[z.Zone] {
				seen[z.Zone] = true
				out = append(out, z.Zone)
			}
		}
	}
	return out
}
