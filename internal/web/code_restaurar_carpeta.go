package web

// Restaurar una carpeta entera como estaba en un @N (docs/diseno/RESTAURAR-Y-COMPARAR.md): la página dice qué cambia archivo
// por archivo y, al confirmar, entra todo como un solo cambio (o una sola propuesta) o no entra nada. Qué se escribe lo calcula
// internal/escritura (carpeta.go), que es lo mismo que usan la API, MCP y jh.

import (
	"context"
	"errors"
	"net/http"
	"path"
	"strconv"
	"strings"

	"jighub/internal/escritura"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/quota"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

const (
	restoreDiffFiles = 20      // archivos cuyo diff se enseña
	restoreDiffBytes = 2 << 20 // lo que se lee para enseñarlos
)

func restoreVerb(ctx context.Context, action string) string {
	switch action {
	case escritura.FolderRecreate:
		return textos.OrgBVuelve.T(ctx)
	case escritura.FolderDelete:
		return textos.OrgBSeBorra.T(ctx)
	}
	return textos.OrgBCambia.T(ctx)
}

// restoreMoved dice a dónde fue o de dónde vino un archivo movido.
func restoreMoved(ctx context.Context, st escritura.FolderStep, dir string) string {
	switch {
	case st.Moved == "":
		return ""
	case st.Action == escritura.FolderDelete:
		return textos.OrgBVinoDe.T(ctx, st.Moved)
	case strings.HasPrefix(st.Moved, dir+"/"):
		return textos.OrgBHoyEstaEn.T(ctx, st.Moved)
	}
	return textos.OrgBHoyEstaEnSeQueda.T(ctx, st.Moved)
}

func (s *Server) restoreLimits(ctx context.Context, direct bool) (escritura.Limits, error) {
	l, err := s.jd.LandLimits(ctx)
	if err != nil {
		return escritura.Limits{}, err
	}
	return escritura.LimitsFor(l, direct), nil
}

// restoreFolderView arma la confirmación. Si ya respondió (nada que restaurar, o jig falló), ok es false.
func (s *Server) restoreFolderView(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User, rel, from string, de, tip uint64) (vm vcodigo.RestoreFolderVM, plan escritura.FolderPlan, lim escritura.Limits, ok bool) {
	ctx := r.Context()
	broken := func(err error) (vcodigo.RestoreFolderVM, escritura.FolderPlan, escritura.Limits, bool) {
		s.jigdFail(w, r, err)
		return vm, plan, lim, false
	}
	direct := s.canDirect(ctx, &u, ref)
	lim, err := s.restoreLimits(ctx, direct)
	if err != nil {
		return broken(err)
	}
	pg, err := s.projectPage(ctx, ref, &u, "codigo", textos.OrgBRestaurarRuta.T(ctx, path.Base(rel)), s.editCrumbs(ref, tip, rel, textos.OrgBRestaurar.T(ctx))...)
	if err != nil {
		return broken(err)
	}
	point := escritura.Point(from, de)
	vm = vcodigo.RestoreFolderVM{Page: pg, Action: ref.Base() + "/restaurar/" + vbase.EscPath(rel), Path: rel, CancelHref: restoreCancelHref(ref.Base(), from, rel),
		From: from, At: de, Tip: tip, Direct: direct, Motive: restoreMotive(ctx, rel, point), MaxFiles: lim.Files, MaxBytes: lim.Bytes}
	plan, err = escritura.PlanFolderFrom(ctx, s.jd, ref.Project.JigdProject, rel, from, de, tip, 0, lim)
	var no *escritura.Refusal
	switch {
	case errors.As(err, &no) && no.Code == "nothing_to_restore":
		s.fail(w, r, http.StatusConflict, textos.OrgBYaComo.T(ctx, point), textos.OrgBMismaCarpeta.T(ctx))
		return vm, plan, lim, false
	case errors.As(err, &no):
		vm.Alert, vm.Problems, vm.Blocked = no.MsgIn(ctx), no.ProblemsIn(ctx), true
		return vm, plan, lim, true
	case err != nil:
		return broken(err)
	}
	if err := s.restoreFolderFiles(ctx, ref, &vm, plan); err != nil {
		return broken(err)
	}
	return vm, plan, lim, true
}

// restoreFolderFiles pone en vm la lista de archivos, con el diff de los primeros, y las zonas protegidas que toca.
func (s *Server) restoreFolderFiles(ctx context.Context, ref vbase.ProjectRef, vm *vcodigo.RestoreFolderVM, plan escritura.FolderPlan) error {
	var read int64
	paths := make([]string, 0, len(plan.Steps))
	vm.Files = make([]vcodigo.RestoreFolderFile, len(plan.Steps))
	for i, st := range plan.Steps {
		paths = append(paths, st.Path)
		f := &vm.Files[i]
		f.Path, f.Verb, f.Moved = st.Path, restoreVerb(ctx, st.Action), restoreMoved(ctx, st, plan.Dir)
		if i >= restoreDiffFiles || read >= restoreDiffBytes {
			continue
		}
		var old, cur vcodigo.EditSnap
		var err error
		if st.Action != escritura.FolderDelete {
			if old, err = s.editSnapshot(jigd.WithTrunk(ctx, plan.From), ref.Project.JigdProject, plan.At, st.Path); err != nil {
				return err
			}
		}
		if st.Action != escritura.FolderRecreate {
			if cur, err = s.editSnapshot(ctx, ref.Project.JigdProject, plan.Tip, st.Path); err != nil {
				return err
			}
		}
		read += int64(len(old.Content) + len(cur.Content))
		if old.Exists && !old.Text() || cur.Exists && !cur.Text() {
			f.Note = textos.OrgBBinarioNoDiff.T(ctx)
			continue
		}
		f.Diff, f.Added, f.Removed, f.Hidden = diffOf(ctx, vbase.ToLF(string(cur.Content)), vbase.ToLF(string(old.Content)))
		if len(f.Diff) == 0 {
			f.Note = textos.OrgBSoloSaltos.T(ctx)
		}
	}
	zones := s.askZones(ctx, ref.Project, paths, zoneAskTime)
	vm.Zone, vm.ZoneUnsure = zones.Union(), zones.Unsure(textos.OrgBEsteCambio.T(ctx))
	return nil
}

func (s *Server) restoreFolderOpen(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User, rel, from string, de, tip uint64) {
	if vm, _, _, ok := s.restoreFolderView(w, r, ref, *u, rel, from, de, tip); ok {
		s.render(w, r, http.StatusOK, vcodigo.RestoreFolderPage(vm))
	}
}

// restoreFolderPost confirma la restauración de una carpeta.
func (s *Server) restoreFolderPost(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User, rel, from string, de, tip uint64) {
	ctx := r.Context()
	vm, plan, lim, ok := s.restoreFolderView(w, r, ref, u, rel, from, de, tip)
	if !ok {
		return
	}
	again := func(status int, msg string) {
		vm.Alert = msg
		s.render(w, r, status, vcodigo.RestoreFolderPage(vm))
	}
	f := editForm{Motive: strings.TrimSpace(r.PostFormValue("motivo")), Notes: strings.TrimSpace(vbase.ToLF(r.PostFormValue("notas")))}
	if f.Motive != "" {
		vm.Motive = f.Motive
	}
	vm.Notes = f.Notes
	if vm.Blocked {
		s.render(w, r, http.StatusUnprocessableEntity, vcodigo.RestoreFolderPage(vm))
		return
	}
	// Lo que se confirma es lo que se vio: si la carpeta cambió después, no se escribe.
	seen, err := strconv.ParseUint(r.PostFormValue("visto"), 10, 64)
	if err != nil || seen == 0 || seen > tip {
		again(http.StatusConflict, textos.OrgBVuelveMirar.T(ctx))
		return
	}
	if seen < tip {
		moved, err := s.jd.DiffRange(ctx, ref.Project.JigdProject, seen, tip, rel, true)
		if err != nil {
			s.jigdFail(w, r, err)
			return
		}
		if len(moved.Files) > 0 {
			again(http.StatusConflict, textos.OrgBCarpetaCambio.T(ctx))
			return
		}
	}
	if msg := checkEditMotiveIn(r.Context(), f, !vm.Direct); msg != "" {
		again(http.StatusUnprocessableEntity, msg)
		return
	}
	direct := vm.Direct && r.PostFormValue("accion") != "proponer"
	if direct != vm.Direct {
		if lim, err = s.restoreLimits(ctx, direct); err != nil {
			s.jigdFail(w, r, err)
			return
		}
	}
	changes, err := plan.Load(ctx, s.jd, ref.Project.JigdProject, lim)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	req := escritura.Request{Base: plan.Tip, Motive: f.Motive, Notes: f.Notes, Changes: changes,
		Task: textos.CodigoEditarTareaRestaurar.T(r.Context(), rel), Origin: textos.CodigoEditarNotaRestaurado.T(r.Context())}
	if from != "" {
		req.Origin = textos.CodigoEditarNotaTomadoDe.T(r.Context(), escritura.Point(from, de))
	}
	// Las confirmadas llegan una a una: una ruta que aparezca después no queda confirmada.
	req.AllowSecrets = r.PostForm["secreto"]
	req.Replace = r.PostForm["reemplazar"]
	res, err := s.saveRequest(ctx, ref, u, req, lim, direct)
	if err != nil {
		var no *escritura.Refusal
		var full *quota.Exceeded
		switch {
		case errors.As(err, &no):
			vm.Problems = no.ProblemsIn(r.Context())
			if no.Code == "likely_clobber" { // lo ya marcado de claves se conserva para el paso siguiente
				vm.Clobber, vm.Secrets = no.Paths, req.AllowSecrets
			}
			if no.Code == "possible_secret" {
				vm.Secrets = no.Paths
			}
			again(no.Status, no.MsgIn(r.Context()))
		case errors.As(err, &full):
			again(http.StatusRequestEntityTooLarge, textos.OrgBNadaEscritoPorque.T(ctx, idioma.Mensaje(ctx, full)))
		default:
			if status, msg, ok := s.writeProblem(w, r, ref, u, err); ok {
				again(status, msg)
				return
			}
			s.logErr(r, err)
			s.jigdFail(w, r, err)
		}
		return
	}
	out := editOutcome{Tx: res.Tx, Pending: res.Pending, Approval: res.Approval, Proposal: res.Proposal, Already: res.AlreadyOpen, SinCheck: res.CheckSkipped}
	s.webChangeDone(w, r, ref, u, out, webChange{Action: "code.restore", What: textos.OrgBRestaurarRuta.T(ctx, rel),
		Detail: map[string]any{"path": rel, "de": escritura.Point(from, de), "files": len(changes)}, Flash: "edit-entro", Back: vcodigo.ParentDir(rel)})
}
