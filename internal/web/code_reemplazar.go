package web

// Buscar y reemplazar en un proyecto (docs/diseno/CAMBIOS-EN-LOTE.md): la página enseña qué cambia archivo por archivo sobre un @N
// y, al confirmar lo marcado, entra como un solo cambio (o una sola propuesta) o no entra nada. Qué se escribe lo calcula
// internal/reemplazo, que es lo mismo que usan la API, MCP y jh.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/authz"
	"jighub/internal/codesearch"
	"jighub/internal/escritura"
	"jighub/internal/quota"
	"jighub/internal/reemplazo"
	"jighub/internal/store"
	"jighub/internal/tope"
)

// ReplaceForm es lo que se escribió en el formulario.
type ReplaceForm struct {
	Find, With, Paths, Exclude string
	Mode                       string // "", "wildcard" o "regex"
	IgnoreCase, Word           bool
}

func readReplaceForm(get func(string) string) ReplaceForm {
	return ReplaceForm{Find: get("buscar"), With: get("nuevo"), Mode: get("modo"), Paths: strings.TrimSpace(get("rutas")), Exclude: strings.TrimSpace(get("excluir")),
		IgnoreCase: get("sin_mayusculas") != "", Word: get("palabra") != ""}
}

func (f ReplaceForm) options() reemplazo.Options {
	split := func(s string) []string {
		return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' })
	}
	return reemplazo.Options{Find: f.Find, With: f.With, Mode: f.Mode, IgnoreCase: f.IgnoreCase, Word: f.Word, Paths: split(f.Paths), Exclude: split(f.Exclude)}
}

// RegexOn dice si la instalación admite expresiones regulares: sin ellas no se ofrecen.
func (ReplaceForm) RegexOn() bool { return codesearch.RegexOn() }

// ReplaceFile es un archivo de la vista previa.
type ReplaceFile struct {
	Path, Secret    string
	Matches, Hidden int
	Added, Removed  int
	Diff            []DiffLine
	Omitted         bool
	Chosen          bool
}

// ReplaceVM es la página: el formulario y, si se buscó algo, la vista previa.
type ReplaceVM struct {
	Page
	Action     string
	Form       ReplaceForm
	Previewed  bool
	Tx         uint64
	Direct     bool // confirmar entra al tronco; si no, crea una propuesta
	Files      []ReplaceFile
	Matches    int
	Binary     int
	Skipped    []reemplazo.Skip
	More       int
	Incomplete string
	Motive     string
	Notes      string
	Alert      string
	Problems   []escritura.Problem
	Secrets    []string // parecen guardar secretos: cada uno se confirma
	Allowed    []string // los ya confirmados
	Zone       *ZoneNote
	ZoneUnsure string
}

func (vm ReplaceVM) SaveLabel() string {
	if vm.Direct {
		return "Reemplazar en el tronco"
	}
	return "Proponer el reemplazo"
}

func (vm ReplaceVM) MotiveLabel() string {
	if vm.Direct {
		return "Motivo del cambio"
	}
	return "Título de la propuesta"
}

// Summary cuenta lo hallado.
func (vm ReplaceVM) Summary() string {
	if len(vm.Files) == 0 {
		return "No hay nada que reemplazar en " + at(vm.Tx) + "."
	}
	return fmt.Sprintf("%s en %s, sobre %s.", plural(vm.Matches, "coincidencia", "coincidencias"), plural(len(vm.Files), "archivo", "archivos"), at(vm.Tx))
}

func (s *Server) registerReplace(p *http.ServeMux) {
	const b = "/{org}/{proj}/reemplazar"
	p.HandleFunc("GET "+b, s.project(s.openingProject(s.replaceOpen)))
	p.HandleFunc("POST "+b, s.project(s.openingProject(s.writer(authz.ProjectPropose, s.replacePost))))
}

func (s *Server) replacePage(ctx context.Context, ref ProjectRef, u *store.User, f ReplaceForm) (ReplaceVM, error) {
	pg, err := s.projectPage(ctx, ref, u, "codigo", "Buscar y reemplazar", Crumb{Label: "Buscar y reemplazar"})
	if err != nil {
		return ReplaceVM{}, err
	}
	return ReplaceVM{Page: pg, Action: ref.Base() + "/reemplazar", Form: f, Direct: s.canDirect(ctx, u, ref)}, nil
}

// replaceFill calcula la vista previa sobre @tx (0: la punta) y la deja en vm. Con falso ya respondió; un rechazo de lo pedido
// queda en vm.Alert con su estado.
func (s *Server) replaceFill(w http.ResponseWriter, r *http.Request, ref ProjectRef, vm *ReplaceVM, tx uint64) (status int, ok bool) {
	ctx := r.Context()
	lim, err := s.restoreLimits(ctx, vm.Direct)
	if err != nil {
		s.jigdFail(w, r, err)
		return 0, false
	}
	o := vm.Form.options()
	plan, err := reemplazo.Run(ctx, reemplazo.Env{JD: s.jd, DB: s.pool}, ref.Project, tx, o, lim)
	var bad *reemplazo.Invalid
	var mem *tope.MemoryError
	switch {
	case errors.As(err, &bad):
		vm.Alert = bad.Msg
		return http.StatusUnprocessableEntity, true
	case errors.As(err, &mem):
		mem.SetHeader(w.Header())
		vm.Alert = mem.UserMessage()
		return mem.Status(), true
	case errors.Is(err, codesearch.ErrQuota):
		tope.SetRetryAfter(w.Header(), tope.RetryIn(err))
		vm.Alert = codesearch.QuotaHint(err)
		return http.StatusTooManyRequests, true
	case errors.Is(err, codesearch.ErrBusy), errors.Is(err, codesearch.ErrListBusy), errors.Is(err, codesearch.ErrListTooBig):
		vm.Alert = "No se pudo mirar ahora: " + err.Error() + "."
		return http.StatusServiceUnavailable, true
	case err != nil:
		s.jigdFail(w, r, err)
		return 0, false
	}
	vm.Previewed, vm.Tx, vm.Matches, vm.Binary, vm.Skipped, vm.More, vm.Incomplete = true, plan.Tx, plan.Matches, plan.Binary, plan.Skipped, plan.MoreSkipped, plan.Incomplete
	if vm.Motive == "" {
		vm.Motive = o.Motive()
	}
	paths := make([]string, 0, len(plan.Files))
	for _, f := range plan.Files {
		x := ReplaceFile{Path: f.Path, Secret: f.Secret, Matches: f.Matches, Added: f.Added, Removed: f.Removed, Omitted: f.DiffOmitted, Chosen: true}
		x.Diff, x.Hidden = diffLines(f.Diff)
		vm.Files = append(vm.Files, x)
		paths = append(paths, f.Path)
		if f.Secret != "" {
			vm.Secrets = append(vm.Secrets, f.Path)
		}
	}
	if len(paths) > 0 {
		zones := s.askZones(ctx, ref.Project, paths, zoneAskTime)
		vm.Zone, vm.ZoneUnsure = zones.Union(), zones.Unsure("este cambio")
	}
	return http.StatusOK, true
}

func (s *Server) replaceOpen(w http.ResponseWriter, r *http.Request, ref ProjectRef, up *store.User) {
	r, ok := s.mayWrite(w, r, ref, up, authz.ProjectPropose) // mirar lee mucho: solo quien puede proponerlo
	if !ok {
		return
	}
	vm, err := s.replacePage(r.Context(), ref, up, readReplaceForm(r.URL.Query().Get))
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	status := http.StatusOK
	if vm.Form.Find != "" {
		tx, err := strconv.ParseUint(r.URL.Query().Get("en"), 10, 63) // desde la página de varios: el @N que allí se contó
		if err != nil {
			tx = 0
		}
		if status, ok = s.replaceFill(w, r, ref, &vm, tx); !ok {
			return
		}
	}
	s.render(w, r, status, replaceView(vm))
}

func (s *Server) replacePost(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	ctx := r.Context()
	vm, err := s.replacePage(ctx, ref, &u, readReplaceForm(r.PostFormValue))
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	if r.PostFormValue("accion") == "proponer" {
		vm.Direct = false
	}
	vm.Motive, vm.Notes = strings.TrimSpace(r.PostFormValue("motivo")), strings.TrimSpace(toLF(r.PostFormValue("notas")))
	motive := vm.Motive
	seen, err := strconv.ParseUint(r.PostFormValue("visto"), 10, 63)
	if err != nil || seen == 0 {
		s.fail(w, r, http.StatusBadRequest, "Vuelve a mirar los cambios", "Falta la vista previa que se confirma. No se escribió nada.")
		return
	}
	status, ok := s.replaceFill(w, r, ref, &vm, seen) // lo que se confirma se calcula sobre lo que se vio
	if !ok {
		return
	}
	vm.Allowed = r.PostForm["secreto"]
	chosen := r.PostForm["archivo"]
	for i := range vm.Files {
		vm.Files[i].Chosen = slices.Contains(chosen, vm.Files[i].Path)
	}
	again := func(status int, msg string) {
		vm.Alert = msg
		s.render(w, r, status, replaceView(vm))
	}
	switch {
	case !vm.Previewed:
		s.render(w, r, status, replaceView(vm))
		return
	case vm.Incomplete != "":
		again(http.StatusUnprocessableEntity, "No se escribió nada: la lista no está completa.")
		return
	case len(chosen) == 0:
		again(http.StatusUnprocessableEntity, "Marca al menos un archivo. No se escribió nada.")
		return
	}
	if msg := checkEditMotive(editForm{Motive: motive}, !vm.Direct); msg != "" {
		again(http.StatusUnprocessableEntity, msg)
		return
	}
	lim, err := s.restoreLimits(ctx, vm.Direct)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	o := vm.Form.options()
	o.Files = chosen
	plan, err := reemplazo.Run(ctx, reemplazo.Env{JD: s.jd, DB: s.pool}, ref.Project, seen, o, lim)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	if plan.Incomplete != "" || len(plan.Files) != len(chosen) {
		again(http.StatusConflict, "Vuelve a mirar los cambios y confirma otra vez. No se escribió nada.")
		return
	}
	if save, _ := s.edicion.limiters(); !save.allow(u.ID.String()) { // el mismo tope que los demás guardados de la web
		again(http.StatusTooManyRequests, overRate(w, r, save, u.ID.String(), editSaves))
		return
	}
	req := escritura.Request{Base: plan.Tx, Motive: motive, Notes: vm.Notes, Changes: plan.Changes(),
		Task: "Buscar y reemplazar desde la web", Origin: fmt.Sprintf("Buscar y reemplazar desde la web de jighub: %d coincidencias, calculado sobre @%d.", plan.Matches, plan.Tx)}
	req.AllowSecrets = vm.Allowed // una a una: una ruta que no se confirmó no entra
	res, err := s.saveRequest(ctx, ref, u, req, lim, vm.Direct)
	if err != nil {
		var no *escritura.Refusal
		var full *quota.Exceeded
		switch {
		case errors.As(err, &no):
			vm.Problems = no.Problems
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
	s.webChangeDone(w, r, ref, u, out, webChange{Action: "code.replace", What: motive,
		Detail: map[string]any{"files": len(plan.Files), "matches": plan.Matches, "base": plan.Tx}, Flash: "edit-entro"})
}
