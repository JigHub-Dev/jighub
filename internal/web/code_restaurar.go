package web

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"path"
	"strconv"
	"strings"
	"unicode/utf8"

	"jighub/internal/escritura"
	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// Restaurar un archivo tal cual estaba en un @N (docs/diseno/RESTAURAR-Y-COMPARAR.md). La página enseña lo que cambia y pide
// confirmar; no hay editor: entra la versión de @N byte a byte, con su permiso de ejecución. Pasa por lo mismo que aplicar una
// sugerencia o revertir: permisos, zonas, aprobaciones, claves retenidas y, si el archivo cambió desde la vista previa, no se
// escribe nada.

// RestoreVM es la confirmación de una restauración.
type RestoreVM struct {
	Page
	Action, Path, CancelHref string
	At, Tip                  uint64
	// From es el tronco del que se toma @At cuando no es principal. Lo que se escribe va siempre a principal.
	From string
	// Seen es cómo estaba el archivo en la punta al pintar la página (seenStamp): si al confirmar es otro, no se escribe.
	Seen       string
	Recreates  bool // el archivo no existe en la punta: se vuelve a crear
	Direct     bool // confirmar entra al tronco; si no, crea una propuesta
	Motive     string
	Notes      string
	Alert      string
	Zone       *ZoneNote
	ZoneUnsure string
	Diff       []DiffLine
	Added      int
	Removed    int
	Hidden     int
	// NoDiff dice por qué no se enseñan las diferencias (binario o demasiado grande); vacío si hay diff.
	NoDiff string
	// Secret: lo que volvería parece traer una clave; restaurar pide marcar que no la lleva.
	Secret bool
	// SoleApprover pide confirmar antes de proteger una zona donde solo aprueba una persona (zonas_aviso.go).
	SoleApprover bool

	old, cur editSnap
	folder   bool // la ruta era una carpeta en @At: sigue code_restaurar_carpeta.go
}

func (vm RestoreVM) SaveLabel() string {
	if vm.Direct {
		return "Restaurar en el tronco"
	}
	return "Proponer la restauración"
}

func (vm RestoreVM) MotiveLabel() string {
	if vm.Direct {
		return "Motivo del cambio"
	}
	return "Título de la propuesta"
}

// Source escribe de dónde sale la versión: `@12`, o `v1@3` si es de otro tronco.
func (vm RestoreVM) Source() string { return escritura.Point(vm.From, vm.At) }

// Elsewhere dice que la versión viene de otro tronco.
func (vm RestoreVM) Elsewhere() bool { return vm.From != "" }

func seenStamp(cur editSnap) string {
	if cur.Exec {
		return cur.Stamp + "+x"
	}
	return cur.Stamp
}

// restoreOpen atiende `GET /{org}/{proj}/restaurar/ruta?de=@N`.
func (s *Server) restoreOpen(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if !s.editGate(w, r, ref, u) {
		return
	}
	// Cada apertura lee dos versiones y las compara: cuenta como una comparación del editor.
	if _, view := s.edicion.limiters(); !view.allow(u.ID.String()) {
		s.fail(w, r, http.StatusTooManyRequests, "Demasiadas comparaciones seguidas", overRate(w, r, view, u.ID.String(), editViews))
		return
	}
	vm, ok := s.restorePlan(w, r, ref, u, r.URL.Query().Get("de"))
	if !ok {
		return
	}
	if vm.folder {
		s.restoreFolderOpen(w, r, ref, u, vm.Path, vm.From, vm.At, vm.Tip)
		return
	}
	s.render(w, r, http.StatusOK, restorePage(vm))
}

// restorePlan lee la versión de @N y la de la punta y arma la confirmación; si no hay nada que restaurar, ya respondió.
func (s *Server) restorePlan(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User, from string) (RestoreVM, bool) {
	ctx := r.Context()
	fail := func(status int, title, msg string) (RestoreVM, bool) {
		s.fail(w, r, status, title, msg)
		return RestoreVM{}, false
	}
	broken := func(err error) (RestoreVM, bool) {
		s.jigdFail(w, r, err)
		return RestoreVM{}, false
	}
	rel, err := checkEditPath(r.PathValue("path"))
	if err != nil {
		return fail(http.StatusNotFound, "Esa ruta no es válida", err.Error())
	}
	trunk, n, latest, ok := parseTxRef(from, "")
	if !ok || latest {
		return fail(http.StatusBadRequest, "Ese @N no vale", "Usa un número de cambio, por ejemplo ?de=@35, o ?de=v1@3 para tomarlo de otro tronco.")
	}
	tip, err := s.editTip(ctx, ref.Project)
	if err != nil {
		return broken(err)
	}
	at := escritura.Point(trunk, n)
	top := tip // hasta dónde llega el tronco del que se toma
	if trunk != "" {
		t, found, err := s.trunkInfo(ctx, ref.Project, trunk)
		if err != nil {
			return broken(err)
		}
		if !found {
			return fail(http.StatusNotFound, "Ese tronco no existe", "No hay un tronco llamado «"+trunk+"» en este proyecto.")
		}
		top = t.Tip
	}
	if n > top {
		return fail(http.StatusNotFound, "Ese cambio todavía no existe", "El tronco va en @"+strconv.FormatUint(top, 10)+".")
	}
	old, err := s.editSnapshot(jigd.WithTrunk(ctx, trunk), ref.Project.JigdProject, n, rel)
	if err != nil {
		return broken(err)
	}
	switch {
	case !old.Exists:
		return fail(http.StatusNotFound, "Esa ruta no existe en "+at, "Pudo crearse después o borrarse antes. Mira su historia para saber en qué @N estuvo.")
	case old.Kind == "dir":
		return RestoreVM{Path: rel, From: trunk, At: n, Tip: tip, folder: true}, true
	case old.Kind != "file":
		return fail(http.StatusUnprocessableEntity, "Esa ruta era un enlace en "+at, "Desde la web no se restauran enlaces.")
	case old.TooBig:
		return fail(http.StatusUnprocessableEntity, "Esa versión no se puede restaurar desde la web",
			"Pesa más de 1 MiB. Con jh restaurar entran hasta 2 MiB.")
	}
	cur, err := s.editSnapshot(ctx, ref.Project.JigdProject, tip, rel)
	if err != nil {
		return broken(err)
	}
	if cur.Exists && cur.Kind != "file" {
		return fail(http.StatusUnprocessableEntity, "No se puede reemplazar lo que hay ahora",
			"En la punta esa ruta es una carpeta o un enlace: desde la web no se reescribe.")
	}
	if cur.Exists && !cur.TooBig && cur.Exec == old.Exec && bytes.Equal(cur.Content, old.Content) {
		return fail(http.StatusConflict, "Ya está como en "+at, "El archivo en la punta es el mismo: no hay nada que restaurar.")
	}
	pg, err := s.projectPage(ctx, ref, u, "codigo", "Restaurar "+path.Base(rel), s.editCrumbs(ref, tip, rel, "Restaurar")...)
	if err != nil {
		return broken(err)
	}
	vm := RestoreVM{Page: pg, Action: ref.Base() + "/restaurar/" + escPath(rel), Path: rel, CancelHref: restoreCancelHref(ref.Base(), trunk, rel),
		From: trunk, At: n, Tip: tip, Seen: seenStamp(cur), Recreates: !cur.Exists, Direct: s.canDirect(ctx, u, ref), Motive: restoreMotive(rel, at), old: old, cur: cur}
	if old.Text() && (!cur.Exists || cur.Text()) {
		vm.Diff, vm.Added, vm.Removed, vm.Hidden = diffOf(ctx, toLF(string(cur.Content)), toLF(string(old.Content)))
	} else {
		vm.NoDiff = "Binario o de más de 1 MiB: no se enseñan las diferencias. Vuelve a pesar " + humanSize(old.Size)
		if cur.Exists {
			vm.NoDiff += "; ahora pesa " + humanSize(cur.Size)
		}
		vm.NoDiff += "."
	}
	vm.Zone, vm.ZoneUnsure = s.editZone(ctx, ref.Project, rel)
	return vm, true
}

// restorePost confirma la restauración (`POST /{org}/{proj}/restaurar/ruta`).
func (s *Server) restorePost(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	if !s.editGate(w, r, ref, &u) {
		return
	}
	save, _ := s.edicion.limiters()
	if !save.allow(u.ID.String()) {
		s.fail(w, r, http.StatusTooManyRequests, "Demasiados guardados seguidos", overRate(w, r, save, u.ID.String(), editSaves))
		return
	}
	vm, ok := s.restorePlan(w, r, ref, &u, r.PostFormValue("de"))
	if !ok {
		return
	}
	if vm.folder {
		s.restoreFolderPost(w, r, ref, u, vm.Path, vm.From, vm.At, vm.Tip)
		return
	}
	again := func(status int, msg string) {
		vm.Alert = msg
		s.render(w, r, status, restorePage(vm))
	}
	f := editForm{Motive: strings.TrimSpace(r.PostFormValue("motivo")), Notes: strings.TrimSpace(toLF(r.PostFormValue("notas")))}
	seen := r.PostFormValue("visto")
	if f.Motive != "" {
		vm.Motive = f.Motive
	}
	vm.Notes = f.Notes
	if seen != vm.Seen {
		again(http.StatusConflict, "El archivo cambió en el tronco desde que viste esta página. No se escribió nada: mira los cambios de ahora y confirma otra vez.")
		return
	}
	if msg := checkEditMotive(f, !vm.Direct); msg != "" {
		again(http.StatusUnprocessableEntity, msg)
		return
	}
	ctx := r.Context()
	if vm.Path == "jig.toml" && r.PostFormValue("zona_sola") != "1" && addsProtection(toLF(string(vm.cur.Content)), toLF(string(vm.old.Content))) && s.soleApprover(ctx, ref.Project) {
		vm.SoleApprover = true
		again(http.StatusOK, "")
		return
	}
	// Una versión de antes puede traer la clave que se quitó después: no vuelve sin confirmarlo.
	if r.PostFormValue("secreto") != vm.Path {
		var now []byte
		if !vm.Recreates {
			now = vm.cur.Content
		}
		if where := escritura.AddedSecret(vm.Path, now, vm.old.Content, vm.Recreates); where != "" {
			vm.Secret = true
			again(http.StatusUnprocessableEntity, "Todavía no se restauró: la versión de antes parece traer una clave, en "+where+". Si es de verdad, no la traigas de vuelta. Si no lo es, marca la casilla de abajo y vuelve a confirmar.")
			return
		}
	}
	plan := vm // quien puede entrar al tronco puede elegir proponer (accion=proponer)
	plan.Direct = vm.Direct && r.PostFormValue("accion") != "proponer"
	out, err := s.restoreSave(ctx, ref, u, f, plan)
	if err != nil {
		if status, msg, ok := s.writeProblem(w, r, ref, u, err); ok {
			again(status, msg)
			return
		}
		s.logErr(r, err)
		s.jigdFail(w, r, err)
		return
	}
	s.webChangeDone(w, r, ref, u, out, webChange{Action: "code.restore", What: "Restaurar " + vm.Path,
		Detail: map[string]any{"path": vm.Path, "de": vm.Source()}, Flash: "edit-entro", Back: parentDir(vm.Path)})
}

// restoreSave entra la versión vieja al tronco (quien puede land) o la deja como propuesta.
func (s *Server) restoreSave(ctx context.Context, ref ProjectRef, u store.User, f editForm, vm RestoreVM) (editOutcome, error) {
	if !vm.Direct {
		pr, err := s.props.Create(ctx, ref.Project, u, proposals.Input{Title: f.Motive, Body: f.Notes, BaseTx: vm.Tip,
			Files: []proposals.FileInput{{Path: vm.Path, Content: vm.old.Content, Executable: vm.old.Exec, SetMode: true}}})
		if err != nil {
			return editOutcome{}, err
		}
		return editOutcome{Proposal: pr.Number}, nil
	}
	ctx = jigd.WithIdentity(ctx, jigd.Identity{Handle: u.Handle})
	agent, human := s.webIdentity(ctx, u)
	ctx, cancel := jigd.Uncut(ctx)
	defer cancel()
	notes := "Restaurado desde la web de jighub."
	if vm.Elsewhere() {
		notes = "Tomado de " + vm.Source() + " desde la web de jighub."
	}
	if f.Notes != "" {
		notes = f.Notes + "\n\n" + notes
	}
	landed, err := s.jd.Land(ctx, jigd.LandInput{Project: ref.Project.JigdProject, Base: vm.Tip, IfUnchangedSince: vm.Tip,
		Files: []jigd.LandFile{{Path: vm.Path, Content: vm.old.Content, Exec: vm.old.Exec}},
		Task:  "Restaurar " + vm.Path + " desde la web", Agent: agent, Human: human, Motive: f.Motive, Notes: notes})
	if err != nil {
		var je *jigd.Error
		if errors.As(err, &je) && je.Code == "Conflict" {
			return editOutcome{}, editFail(http.StatusConflict, "El archivo cambió en el tronco mientras confirmabas. No se escribió nada: vuelve a abrir la restauración.")
		}
		return editOutcome{}, err
	}
	switch {
	case landed.NothingToLand:
		return editOutcome{}, editFail(http.StatusUnprocessableEntity, "jig dice que no hay nada que entrar: el tronco ya tiene exactamente este contenido.")
	case landed.IsPending():
		return editOutcome{Pending: true, Approval: landed.Approval}, nil
	}
	s.registrarAutoria(ctx, ref.Project.ID, landed.Tx, u.ID, u.ID)
	return editOutcome{Tx: landed.Tx, SinCheck: landed.CheckSkipped}, nil
}

// restoreMotive es el motivo que se propone, siempre dentro de lo que admite el formulario.
func restoreMotive(rel, at string) string {
	for _, name := range []string{rel, path.Base(rel)} {
		if m := "Restaurar " + name + " como estaba en " + at; utf8.RuneCountInString(m) <= maxEditMotive {
			return m
		}
	}
	return "Restaurar un archivo como estaba en " + at
}

// restoreCancelHref es la historia de la que se venía.
func restoreCancelHref(base, trunk, rel string) string {
	h := base + "/historia/" + escPath(rel)
	if trunk != "" {
		h += "?hasta=" + tipSeg(trunk)
	}
	return h
}

// restoreFromHref abre la restauración en principal de rel como está en trunk@tx.
func restoreFromHref(base, trunk, rel string, tx uint64) string {
	return base + "/restaurar/" + escPath(rel) + "?de=" + refSeg(trunk, tx)
}

// restoreHref es la dirección que abre la restauración de rel como estaba en @tx.
func restoreHref(base, rel string, tx uint64) string {
	return base + "/restaurar/" + escPath(rel) + "?de=" + strconv.FormatUint(tx, 10)
}
