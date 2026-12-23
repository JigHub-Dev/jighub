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
	"jighub/internal/jigd"
	"jighub/internal/quota"
	"jighub/internal/store"
)

const (
	restoreDiffFiles = 20      // archivos cuyo diff se enseña
	restoreDiffBytes = 2 << 20 // lo que se lee para enseñarlos
)

// RestoreFolderVM es la confirmación de la restauración de una carpeta.
type RestoreFolderVM struct {
	Page
	Action, Path, CancelHref string
	At, Tip                  uint64
	From                     string // tronco del que se toma @At; "" es principal
	Direct                   bool   // confirmar entra al tronco; si no, crea una propuesta
	Motive, Notes, Alert     string
	Zone                     *ZoneNote
	ZoneUnsure               string
	Files                    []RestoreFolderFile
	Problems                 []escritura.Problem
	Secrets                  []string // parecen guardar secretos: hay que confirmarlo
	MaxFiles                 int
	MaxBytes                 int64
	Blocked                  bool // no se puede restaurar entera: no hay formulario
}

// RestoreFolderFile es lo que le pasa a un archivo. Diff va vacío si no se enseña (Note dice por qué).
type RestoreFolderFile struct {
	Path, Verb, Moved, Note string
	Diff                    []DiffLine
	Added, Removed, Hidden  int
}

func (vm RestoreFolderVM) SaveLabel() string {
	if vm.Direct {
		return "Restaurar en el tronco"
	}
	return "Proponer la restauración"
}

func (vm RestoreFolderVM) MotiveLabel() string {
	if vm.Direct {
		return "Motivo del cambio"
	}
	return "Título de la propuesta"
}

// Source escribe de dónde sale la carpeta: `@12`, o `v1@3` si es de otro tronco.
func (vm RestoreFolderVM) Source() string { return escritura.Point(vm.From, vm.At) }

func restoreVerb(action string) string {
	switch action {
	case escritura.FolderRecreate:
		return "Vuelve"
	case escritura.FolderDelete:
		return "Se borra"
	}
	return "Cambia"
}

// restoreMoved dice a dónde fue o de dónde vino un archivo movido.
func restoreMoved(st escritura.FolderStep, dir string) string {
	switch {
	case st.Moved == "":
		return ""
	case st.Action == escritura.FolderDelete:
		return "Vino de " + st.Moved
	case strings.HasPrefix(st.Moved, dir+"/"):
		return "Hoy está en " + st.Moved
	}
	return "Hoy está en " + st.Moved + ", que se queda donde está"
}

func (s *Server) restoreLimits(ctx context.Context, direct bool) (escritura.Limits, error) {
	l, err := s.jd.LandLimits(ctx)
	if err != nil {
		return escritura.Limits{}, err
	}
	return escritura.LimitsFor(l, direct), nil
}

// restoreFolderView arma la confirmación. Si ya respondió (nada que restaurar, o jig falló), ok es false.
func (s *Server) restoreFolderView(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User, rel, from string, de, tip uint64) (vm RestoreFolderVM, plan escritura.FolderPlan, lim escritura.Limits, ok bool) {
	ctx := r.Context()
	broken := func(err error) (RestoreFolderVM, escritura.FolderPlan, escritura.Limits, bool) {
		s.jigdFail(w, r, err)
		return vm, plan, lim, false
	}
	direct := s.canDirect(ctx, &u, ref)
	lim, err := s.restoreLimits(ctx, direct)
	if err != nil {
		return broken(err)
	}
	pg, err := s.projectPage(ctx, ref, &u, "codigo", "Restaurar "+path.Base(rel), s.editCrumbs(ref, tip, rel, "Restaurar")...)
	if err != nil {
		return broken(err)
	}
	point := escritura.Point(from, de)
	vm = RestoreFolderVM{Page: pg, Action: ref.Base() + "/restaurar/" + escPath(rel), Path: rel, CancelHref: restoreCancelHref(ref.Base(), from, rel),
		From: from, At: de, Tip: tip, Direct: direct, Motive: restoreMotive(rel, point), MaxFiles: lim.Files, MaxBytes: lim.Bytes}
	plan, err = escritura.PlanFolderFrom(ctx, s.jd, ref.Project.JigdProject, rel, from, de, tip, 0, lim)
	var no *escritura.Refusal
	switch {
	case errors.As(err, &no) && no.Code == "nothing_to_restore":
		s.fail(w, r, http.StatusConflict, "Ya está como en "+point, "La carpeta en la punta es la misma: no hay nada que restaurar.")
		return vm, plan, lim, false
	case errors.As(err, &no):
		vm.Alert, vm.Problems, vm.Blocked = no.Msg, no.Problems, true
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
func (s *Server) restoreFolderFiles(ctx context.Context, ref ProjectRef, vm *RestoreFolderVM, plan escritura.FolderPlan) error {
	var read int64
	paths := make([]string, 0, len(plan.Steps))
	vm.Files = make([]RestoreFolderFile, len(plan.Steps))
	for i, st := range plan.Steps {
		paths = append(paths, st.Path)
		f := &vm.Files[i]
		f.Path, f.Verb, f.Moved = st.Path, restoreVerb(st.Action), restoreMoved(st, plan.Dir)
		if i >= restoreDiffFiles || read >= restoreDiffBytes {
			continue
		}
		var old, cur editSnap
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
			f.Note = "Binario o de más de 1 MiB: no se enseña el diff."
			continue
		}
		f.Diff, f.Added, f.Removed, f.Hidden = diffOf(ctx, toLF(string(cur.Content)), toLF(string(old.Content)))
		if len(f.Diff) == 0 {
			f.Note = "El texto es el mismo: solo cambian los saltos de línea o el permiso de ejecución."
		}
	}
	zones := s.askZones(ctx, ref.Project, paths, zoneAskTime)
	vm.Zone, vm.ZoneUnsure = zones.Union(), zones.Unsure("este cambio")
	return nil
}

func (s *Server) restoreFolderOpen(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User, rel, from string, de, tip uint64) {
	if vm, _, _, ok := s.restoreFolderView(w, r, ref, *u, rel, from, de, tip); ok {
		s.render(w, r, http.StatusOK, restoreFolderPage(vm))
	}
}

// restoreFolderPost confirma la restauración de una carpeta.
func (s *Server) restoreFolderPost(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User, rel, from string, de, tip uint64) {
	ctx := r.Context()
	vm, plan, lim, ok := s.restoreFolderView(w, r, ref, u, rel, from, de, tip)
	if !ok {
		return
	}
	again := func(status int, msg string) {
		vm.Alert = msg
		s.render(w, r, status, restoreFolderPage(vm))
	}
	f := editForm{Motive: strings.TrimSpace(r.PostFormValue("motivo")), Notes: strings.TrimSpace(toLF(r.PostFormValue("notas")))}
	if f.Motive != "" {
		vm.Motive = f.Motive
	}
	vm.Notes = f.Notes
	if vm.Blocked {
		s.render(w, r, http.StatusUnprocessableEntity, restoreFolderPage(vm))
		return
	}
	// Lo que se confirma es lo que se vio: si la carpeta cambió después, no se escribe.
	seen, err := strconv.ParseUint(r.PostFormValue("visto"), 10, 64)
	if err != nil || seen == 0 || seen > tip {
		again(http.StatusConflict, "Vuelve a mirar los cambios y confirma otra vez. No se escribió nada.")
		return
	}
	if seen < tip {
		moved, err := s.jd.DiffRange(ctx, ref.Project.JigdProject, seen, tip, rel, true)
		if err != nil {
			s.jigdFail(w, r, err)
			return
		}
		if len(moved.Files) > 0 {
			again(http.StatusConflict, "La carpeta cambió en el tronco desde que viste esta página. No se escribió nada: mira los cambios de ahora y confirma otra vez.")
			return
		}
	}
	if msg := checkEditMotive(f, !vm.Direct); msg != "" {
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
		Task: "Restaurar " + rel + " desde la web", Origin: "Restaurado desde la web de jighub."}
	if from != "" {
		req.Origin = "Tomado de " + escritura.Point(from, de) + " desde la web de jighub."
	}
	// Las confirmadas llegan una a una: una ruta que aparezca después no queda confirmada.
	req.AllowSecrets = r.PostForm["secreto"]
	res, err := s.saveRequest(ctx, ref, u, req, lim, direct)
	if err != nil {
		var no *escritura.Refusal
		var full *quota.Exceeded
		switch {
		case errors.As(err, &no):
			vm.Problems = no.Problems
			if no.Code == "possible_secret" {
				vm.Secrets = no.Paths
			}
			again(no.Status, no.Msg)
		case errors.As(err, &full):
			again(http.StatusRequestEntityTooLarge, "No se escribió nada: "+full.Error()+".")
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
	out := editOutcome{Tx: res.Tx, Pending: res.Pending, Approval: res.Approval, Proposal: res.Proposal, SinCheck: res.CheckSkipped}
	s.webChangeDone(w, r, ref, u, out, webChange{Action: "code.restore", What: "Restaurar " + rel,
		Detail: map[string]any{"path": rel, "de": escritura.Point(from, de), "files": len(changes)}, Flash: "edit-entro", Back: parentDir(rel)})
}
