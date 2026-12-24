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
	"jighub/internal/reglaclaves"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

// Restaurar un archivo tal cual estaba en un @N (docs/diseno/RESTAURAR-Y-COMPARAR.md). La página enseña lo que cambia y pide
// confirmar; no hay editor: entra la versión de @N byte a byte, con su permiso de ejecución. Pasa por lo mismo que aplicar una
// sugerencia o revertir: permisos, zonas, aprobaciones, claves retenidas y, si el archivo cambió desde la vista previa, no se
// escribe nada.

func seenStamp(cur vcodigo.EditSnap) string {
	if cur.Exec {
		return cur.Stamp + "+x"
	}
	return cur.Stamp
}

// restoreOpen atiende `GET /{org}/{proj}/restaurar/ruta?de=@N`.
func (s *Server) restoreOpen(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if !s.editGate(w, r, ref, u) {
		return
	}
	// Cada apertura lee dos versiones y las compara: cuenta como una comparación del editor.
	if _, view := s.edicion.limiters(); !view.allow(u.ID.String()) {
		s.fail(w, r, http.StatusTooManyRequests, "Demasiadas comparaciones seguidas", overRate(w, r, view, u.ID.String(), vcodigo.EditViews))
		return
	}
	vm, ok := s.restorePlan(w, r, ref, u, r.URL.Query().Get("de"))
	if !ok {
		return
	}
	if vm.Folder {
		s.restoreFolderOpen(w, r, ref, u, vm.Path, vm.From, vm.At, vm.Tip)
		return
	}
	s.render(w, r, http.StatusOK, vcodigo.RestorePage(vm))
}

// restorePlan lee la versión de @N y la de la punta y arma la confirmación; si no hay nada que restaurar, ya respondió.
func (s *Server) restorePlan(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User, from string) (vcodigo.RestoreVM, bool) {
	ctx := r.Context()
	fail := func(status int, title, msg string) (vcodigo.RestoreVM, bool) {
		s.fail(w, r, status, title, msg)
		return vcodigo.RestoreVM{}, false
	}
	broken := func(err error) (vcodigo.RestoreVM, bool) {
		s.jigdFail(w, r, err)
		return vcodigo.RestoreVM{}, false
	}
	rel, err := vcodigo.CheckEditPath(r.PathValue("path"))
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
		return vcodigo.RestoreVM{Path: rel, From: trunk, At: n, Tip: tip, Folder: true}, true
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
	vm := vcodigo.RestoreVM{Page: pg, Action: ref.Base() + "/restaurar/" + vbase.EscPath(rel), Path: rel, CancelHref: restoreCancelHref(ref.Base(), trunk, rel),
		From: trunk, At: n, Tip: tip, Seen: seenStamp(cur), Recreates: !cur.Exists, Direct: s.canDirect(ctx, u, ref), Motive: restoreMotive(rel, at), Old: old, Cur: cur}
	if old.Text() && (!cur.Exists || cur.Text()) {
		vm.Diff, vm.Added, vm.Removed, vm.Hidden = diffOf(ctx, vbase.ToLF(string(cur.Content)), vbase.ToLF(string(old.Content)))
	} else {
		vm.NoDiff = "Binario o de más de 1 MiB: no se enseñan las diferencias. Vuelve a pesar " + vbase.HumanSize(old.Size)
		if cur.Exists {
			vm.NoDiff += "; ahora pesa " + vbase.HumanSize(cur.Size)
		}
		vm.NoDiff += "."
	}
	vm.Zone, vm.ZoneUnsure = s.editZone(ctx, ref.Project, rel)
	return vm, true
}

// restorePost confirma la restauración (`POST /{org}/{proj}/restaurar/ruta`).
func (s *Server) restorePost(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	if !s.editGate(w, r, ref, &u) {
		return
	}
	save, _ := s.edicion.limiters()
	if !save.allow(u.ID.String()) {
		s.fail(w, r, http.StatusTooManyRequests, "Demasiados guardados seguidos", overRate(w, r, save, u.ID.String(), vcodigo.EditSaves))
		return
	}
	vm, ok := s.restorePlan(w, r, ref, &u, r.PostFormValue("de"))
	if !ok {
		return
	}
	if vm.Folder {
		s.restoreFolderPost(w, r, ref, u, vm.Path, vm.From, vm.At, vm.Tip)
		return
	}
	again := func(status int, msg string) {
		vm.Alert = msg
		s.render(w, r, status, vcodigo.RestorePage(vm))
	}
	f := editForm{Motive: strings.TrimSpace(r.PostFormValue("motivo")), Notes: strings.TrimSpace(vbase.ToLF(r.PostFormValue("notas")))}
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
	if vm.Path == "jig.toml" && r.PostFormValue("zona_sola") != "1" && addsProtection(vbase.ToLF(string(vm.Cur.Content)), vbase.ToLF(string(vm.Old.Content))) && s.soleApprover(ctx, ref.Project) {
		vm.SoleApprover = true
		again(http.StatusOK, "")
		return
	}
	// Una versión de antes puede traer la clave que se quitó después: no vuelve sin confirmarlo.
	var now []byte
	if !vm.Recreates {
		now = vm.Cur.Content
	}
	rule := reglaclaves.For(r.Context(), s.jd, ref.Project.JigdProject).Confirm(r.PostFormValue("secreto"))
	if where := escritura.AddedSecret(rule, vm.Path, now, vm.Old.Content, vm.Recreates); where != "" {
		if no := escritura.Unconfirmable(rule, []string{vm.Path}, []string{where}); no != nil {
			again(no.Status, no.Msg)
			return
		}
		vm.Secret = true
		again(http.StatusUnprocessableEntity, "Todavía no se restauró: la versión de antes parece traer una clave, en "+where+". Si es de verdad, no la traigas de vuelta. Si no lo es, marca la casilla de abajo y vuelve a confirmar.")
		return
	}
	plan := vm // quien puede entrar al tronco puede elegir proponer (accion=proponer)
	plan.Direct = vm.Direct && r.PostFormValue("accion") != "proponer"
	f.Replace = r.PostForm["reemplazar"]
	out, err := s.restoreSave(ctx, ref, u, f, plan)
	if err != nil {
		if files, ok := jigd.ClobberOf(err); ok {
			vm.Clobber, vm.SecretOK = files, r.PostFormValue("secreto") == vm.Path
		}
		if status, msg, ok := s.writeProblem(w, r, ref, u, err); ok {
			again(status, msg)
			return
		}
		s.logErr(r, err)
		s.jigdFail(w, r, err)
		return
	}
	s.webChangeDone(w, r, ref, u, out, webChange{Action: "code.restore", What: "Restaurar " + vm.Path,
		Detail: map[string]any{"path": vm.Path, "de": vm.Source()}, Flash: "edit-entro", Back: vcodigo.ParentDir(vm.Path)})
}

// restoreSave entra la versión vieja al tronco (quien puede land) o la deja como propuesta.
func (s *Server) restoreSave(ctx context.Context, ref vbase.ProjectRef, u store.User, f editForm, vm vcodigo.RestoreVM) (editOutcome, error) {
	if !vm.Direct {
		pr, err := s.props.Create(ctx, ref.Project, u, proposals.Input{Title: f.Motive, Body: f.Notes, BaseTx: vm.Tip,
			Files: []proposals.FileInput{{Path: vm.Path, Content: vm.Old.Content, Executable: vm.Old.Exec, SetMode: true}}})
		if err != nil {
			return editOutcome{}, err
		}
		return editOutcome{Proposal: pr.Number, Already: pr.AlreadyOpen}, nil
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
		Files: []jigd.LandFile{{Path: vm.Path, Content: vm.Old.Content, Exec: vm.Old.Exec}},
		Task:  "Restaurar " + vm.Path + " desde la web", Agent: agent, Human: human, Motive: f.Motive, Notes: notes, Replace: f.Replace, ClobberGuard: true})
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
		if m := "Restaurar " + name + " como estaba en " + at; utf8.RuneCountInString(m) <= vcodigo.MaxEditMotive {
			return m
		}
	}
	return "Restaurar un archivo como estaba en " + at
}

// restoreCancelHref es la historia de la que se venía.
func restoreCancelHref(base, trunk, rel string) string {
	h := base + "/historia/" + vbase.EscPath(rel)
	if trunk != "" {
		h += "?hasta=" + vbase.TipSeg(trunk)
	}
	return h
}
