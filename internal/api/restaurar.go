package api

// `POST /api/v1/projects/{org}/{project}/restore`: deja un archivo, o una carpeta entera, como estaba en un @N con una sola
// llamada (docs/diseno/RESTAURAR-Y-COMPARAR.md). Calcula qué hay que escribir y entrega el envío a commit (commits.go), que
// decide todo lo demás.

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"jighub/internal/authz"
	"jighub/internal/escritura"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

type restoreIn struct {
	Path string `json:"path"`
	Tx   uint64 `json:"tx"`
	// Trunk es el tronco al que pertenece Tx cuando no es principal. Lo que se escribe va siempre a principal.
	Trunk string `json:"trunk,omitempty"`
	// BaseTx es el @N en el que se miró el tronco; sin él, la punta.
	BaseTx       uint64   `json:"base_tx,omitempty"`
	Motive       string   `json:"motive,omitempty"`
	Notes        string   `json:"notes,omitempty"`
	AllowSecrets []string `json:"allow_secrets,omitempty"`
	// AllowMassDelete confirma que se borre mucho al restaurar una carpeta (409 `mass_delete`).
	AllowMassDelete bool `json:"allow_mass_delete,omitempty"`
	// Replace confirma que un archivo vuelva a un contenido que quita casi todo lo de ahora (409 `likely_clobber`).
	Replace []string `json:"replace,omitempty"`
	// DryRun solo dice qué cambiaría: no escribe.
	DryRun bool `json:"dry_run,omitempty"`
}

// restoreOut es lo de un envío y, con `dry_run`, lo que cambiaría.
type restoreOut struct {
	commitOut
	Changes []escritura.FolderStep `json:"changes,omitempty"`
}

// restoreState es un archivo en un @N.
type restoreState struct {
	exists bool
	info   jigd.CatInfo
}

func (s restoreState) exec() bool {
	n, err := strconv.ParseUint(strings.TrimSpace(s.info.Mode), 8, 32)
	return s.info.Executable || (err == nil && n&0o111 != 0)
}

func (s restoreState) file() bool {
	return s.info.Kind != "dir" && s.info.Kind != "symlink" && s.info.Kind != "link" && s.info.Target == ""
}

// restoreStat mira rel en @tx. Si no está, o un tramo de la ruta es un archivo, no existe.
func (a *API) restoreStat(r *http.Request, project string, tx uint64, rel string) (restoreState, error) {
	info, err := a.t.JD.Cat(r.Context(), project, tx, rel)
	var je *jigd.Error
	switch {
	case jigd.IsNotFound(err), errors.As(err, &je) && je.Code == "InvalidArgument":
		return restoreState{}, nil
	case err != nil:
		return restoreState{}, err
	}
	return restoreState{exists: true, info: info}, nil
}

func (a *API) restoreFile(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	// Antes de leer nada; commit vuelve a mirarlo todo.
	if !a.writesDirect(r.Context(), c, p) && !a.can(r.Context(), c, authz.ProjectPropose, p) {
		a.deny(w, r, c, authz.ProjectPropose, "project", p.ID.String())
		return
	}
	if a.t.JD == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta instalación no puede escribir archivos por la API ahora mismo.")
		return
	}
	var in restoreIn
	if !decodeBody(w, r, &in) {
		return
	}
	rel, good := cleanPath(in.Path)
	if !good || rel == "" || in.Tx == 0 {
		fail(w, http.StatusUnprocessableEntity, "invalid", "Di `path` (la ruta de un archivo o de una carpeta) y `tx` (el @N del que se toma).")
		return
	}
	if r, good = a.heavy(w, r, readMemory); !good {
		return
	}
	lr, err := a.t.JD.Log(r.Context(), p.JigdProject, 0, 0, 1)
	if err != nil {
		a.failJD(w, err)
		return
	}
	base := in.BaseTx
	if base == 0 {
		base = lr.Tip
	}
	if in.Trunk == jigd.Principal {
		in.Trunk = ""
	}
	top := lr.Tip // hasta dónde llega el tronco del que se toma
	if in.Trunk != "" {
		list, err := a.t.JD.Trunks(jigd.WithTrunk(r.Context(), ""), p.JigdProject)
		if err != nil {
			a.failJD(w, err)
			return
		}
		t, found := list.Find(in.Trunk)
		if !found {
			fail(w, http.StatusNotFound, "not_found", "Ese tronco no existe en este proyecto.")
			return
		}
		top = t.Tip
	}
	if in.Tx > top || base > lr.Tip {
		fail(w, http.StatusNotFound, "not_found", "Ese cambio todavía no existe: el tronco va en @"+strconv.FormatUint(top, 10)+".")
		return
	}
	at := escritura.Point(in.Trunk, in.Tx)
	// then lee del tronco del que se toma; r, de principal.
	then := r.WithContext(jigd.WithTrunk(r.Context(), in.Trunk))
	old, err := a.restoreStat(then, p.JigdProject, in.Tx, rel)
	if err != nil {
		a.failJD(w, err)
		return
	}
	switch {
	case !old.exists:
		fail(w, http.StatusNotFound, "not_found", "Esa ruta no existe en "+at+".")
		return
	case old.info.Kind == "dir":
		a.restoreFolder(w, r, c, p, in, rel, lr.Tip)
		return
	case !old.file():
		fail(w, http.StatusUnprocessableEntity, "invalid", "En "+at+" esa ruta era un enlace: no se restaura desde aquí. Vuelve a crearlo desde una carpeta de jig.")
		return
	case old.info.Size > maxFileBytes:
		fail(w, http.StatusUnprocessableEntity, "too_large", "El archivo pasa de 2 MiB; la API no lo restaura. Desde una carpeta de jig: jig cat @"+strconv.FormatUint(in.Tx, 10)+" <ruta> > <ruta>, y jig land.")
		return
	}
	cur, err := a.restoreStat(r, p.JigdProject, base, rel)
	if err != nil {
		a.failJD(w, err)
		return
	}
	if cur.exists && !cur.file() {
		fail(w, http.StatusUnprocessableEntity, "invalid", "Ahora esa ruta es una carpeta o un enlace: no se reemplaza. Muévela o elimínala antes (POST …/move) y repite.")
		return
	}
	data, _, err := a.t.JD.ReadFile(then.Context(), p.JigdProject, in.Tx, rel, maxFileBytes+1)
	if err != nil {
		a.failJD(w, err)
		return
	}
	if cur.exists && cur.exec() == old.exec() && cur.info.Size == old.info.Size {
		now, _, err := a.t.JD.ReadFile(r.Context(), p.JigdProject, base, rel, maxFileBytes+1)
		if err != nil {
			a.failJD(w, err)
			return
		}
		if bytes.Equal(now, data) {
			fail(w, http.StatusConflict, "nothing_to_restore", "El archivo ya está como en "+at+": no hay nada que restaurar.")
			return
		}
	}
	if in.DryRun {
		action := escritura.FolderChange
		if !cur.exists {
			action = escritura.FolderRecreate
		}
		writeRestorePlan(w, base, []escritura.FolderStep{{Path: rel, Action: action, Size: old.info.Size}})
		return
	}
	content := base64.StdEncoding.EncodeToString(data)
	a.commitBuilt(w, r, c, commitIn{BaseTx: base, Motive: restoreAPIMotive(in.Motive, rel, "un archivo", at), Notes: in.Notes, AllowSecrets: in.AllowSecrets, Replace: in.Replace,
		Files: commitFiles{{Path: rel, ContentBase64: &content, Executable: old.exec()}}})
}

// restoreFolder deja la carpeta rel como estaba en in.Tx: un solo cambio con todo lo que difiere, o nada.
func (a *API) restoreFolder(w http.ResponseWriter, r *http.Request, c caller, p store.Project, in restoreIn, rel string, tip uint64) {
	direct := a.writesDirect(r.Context(), c, p)
	limits, err := a.t.JD.LandLimits(r.Context())
	if err != nil {
		a.failJD(w, err)
		return
	}
	lim := escritura.LimitsFor(limits, direct)
	plan, err := escritura.PlanFolderFrom(r.Context(), a.t.JD, p.JigdProject, rel, in.Trunk, in.Tx, tip, in.BaseTx, lim)
	if err != nil {
		a.failCommit(w, r, c, p, in.BaseTx, direct, err)
		return
	}
	if in.DryRun {
		writeRestorePlan(w, plan.Tip, plan.Steps)
		return
	}
	changes, err := plan.Load(r.Context(), a.t.JD, p.JigdProject, lim)
	if err != nil {
		a.failJD(w, err)
		return
	}
	out := commitFor(plan.Tip, restoreAPIMotive(in.Motive, rel, "una carpeta", escritura.Point(in.Trunk, in.Tx)), changes...)
	out.Notes, out.AllowSecrets, out.AllowMassDelete, out.Replace = in.Notes, in.AllowSecrets, in.AllowMassDelete, in.Replace
	if slices.Contains(in.AllowSecrets, rel) { // confirmar la carpeta confirma lo que se restaura dentro
		for _, ch := range changes {
			out.AllowSecrets = append(out.AllowSecrets, ch.Path)
		}
	}
	a.commitBuilt(w, r, c, out)
}

// commitFor es el cuerpo de /commits para unos cambios calculados aquí.
func commitFor(base uint64, motive string, changes ...escritura.Change) commitIn {
	files := make(commitFiles, len(changes))
	for i, ch := range changes {
		files[i] = commitFileIn{Path: ch.Path, Delete: ch.Delete, Executable: ch.Executable}
		if !ch.Delete {
			content := base64.StdEncoding.EncodeToString(ch.Content)
			files[i].ContentBase64 = &content
		}
	}
	return commitIn{BaseTx: base, Motive: motive, Files: files}
}

func writeRestorePlan(w http.ResponseWriter, base uint64, steps []escritura.FolderStep) {
	_ = json.NewEncoder(w).Encode(restoreOut{commitOut: commitOut{BaseTx: base, Files: len(steps), DryRun: true}, Changes: steps})
}

// restoreAPIMotive es el motivo dado o, sin él, uno que cabe siempre.
func restoreAPIMotive(given, rel, what, at string) string {
	if m := strings.TrimSpace(given); m != "" {
		return m
	}
	for _, name := range []string{rel, path.Base(rel)} {
		if m := "Restaurar " + name + " como estaba en " + at; utf8.RuneCountInString(m) <= escritura.MaxMotive {
			return m
		}
	}
	return "Restaurar " + what + " como estaba en " + at
}

// commitBuilt entrega a commit un envío armado aquí, con las mismas puertas que /commits.
func (a *API) commitBuilt(w http.ResponseWriter, r *http.Request, c caller, in commitIn) {
	body, err := json.Marshal(in)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo preparar el envío.")
		return
	}
	r.Body, r.ContentLength = io.NopCloser(bytes.NewReader(body)), int64(len(body))
	r.Header.Set("Content-Type", "application/json")
	a.commit(w, r, c, true)
}
