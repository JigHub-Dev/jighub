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
	"jighub/internal/idioma"
	"jighub/internal/quota"
	"jighub/internal/reemplazo"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tope"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

func readReplaceForm(get func(string) string) vcodigo.ReplaceForm {
	return vcodigo.ReplaceForm{Find: get("buscar"), With: get("nuevo"), Mode: get("modo"), Paths: strings.TrimSpace(get("rutas")), Exclude: strings.TrimSpace(get("excluir")),
		IgnoreCase: get("sin_mayusculas") != "", Word: get("palabra") != ""}
}

func (s *Server) registerReplace(p *http.ServeMux) {
	const b = "/{org}/{proj}/reemplazar"
	p.HandleFunc("GET "+b, s.project(s.openingProject(s.replaceOpen)))
	p.HandleFunc("POST "+b, s.project(s.openingProject(s.writer(authz.ProjectPropose, s.replacePost))))
}

func (s *Server) replacePage(ctx context.Context, ref vbase.ProjectRef, u *store.User, f vcodigo.ReplaceForm) (vcodigo.ReplaceVM, error) {
	pg, err := s.projectPage(ctx, ref, u, "codigo", textos.CodigoEditarBuscarReemplazar.T(ctx), vbase.Crumb{Label: textos.CodigoEditarBuscarReemplazar.T(ctx)})
	if err != nil {
		return vcodigo.ReplaceVM{}, err
	}
	return vcodigo.ReplaceVM{Page: pg, Action: ref.Base() + "/reemplazar", Form: f, Direct: s.canDirect(ctx, u, ref)}, nil
}

// replaceFill calcula la vista previa sobre @tx (0: la punta), la deja en vm y devuelve el plan y los topes con que salió. Con
// ok falso ya respondió; un rechazo de lo pedido queda en vm.Alert con su estado.
func (s *Server) replaceFill(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, vm *vcodigo.ReplaceVM, tx uint64) (plan reemplazo.Plan, lim escritura.Limits, status int, ok bool) {
	ctx := r.Context()
	lim, err := s.restoreLimits(ctx, vm.Direct)
	if err != nil {
		s.jigdFail(w, r, err)
		return plan, lim, 0, false
	}
	o := vm.Form.Options()
	plan, err = reemplazo.Run(ctx, reemplazo.Env{JD: s.jd, DB: s.pool}, ref.Project, tx, o, lim)
	var bad *reemplazo.Invalid
	var mem *tope.MemoryError
	switch {
	case errors.As(err, &bad):
		vm.Alert = bad.Mensaje(ctx)
		return plan, lim, http.StatusUnprocessableEntity, true
	case errors.As(err, &mem):
		mem.SetHeader(w.Header())
		vm.Alert = mem.UserMessageIn(r.Context())
		return plan, lim, mem.Status(), true
	case errors.Is(err, codesearch.ErrQuota):
		tope.SetRetryAfter(w.Header(), tope.RetryIn(err))
		vm.Alert = codesearch.QuotaHintFor(r.Context(), err)
		return plan, lim, http.StatusTooManyRequests, true
	case errors.Is(err, codesearch.ErrBusy), errors.Is(err, codesearch.ErrListBusy), errors.Is(err, codesearch.ErrListTooBig):
		vm.Alert = textos.CodigoEditarNoPudoMirar.T(ctx, idioma.Mensaje(ctx, err))
		return plan, lim, http.StatusServiceUnavailable, true
	case err != nil:
		s.jigdFail(w, r, err)
		return plan, lim, 0, false
	}
	vm.Previewed, vm.Tx, vm.Matches, vm.Binary, vm.Skipped, vm.More, vm.Incomplete = true, plan.Tx, plan.Matches, plan.Binary, plan.Skipped, plan.MoreSkipped, plan.Incomplete
	if vm.Motive == "" {
		vm.Motive = o.MotiveEn(ctx)
	}
	paths := make([]string, 0, len(plan.Files))
	for _, f := range plan.Files {
		x := vcodigo.ReplaceFile{Path: f.Path, Secret: f.Secret, Matches: f.Matches, Added: f.Added, Removed: f.Removed, Omitted: f.DiffOmitted, Chosen: true}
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
	return plan, lim, http.StatusOK, true
}

func (s *Server) replaceOpen(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, up *store.User) {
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
		if _, _, status, ok = s.replaceFill(w, r, ref, &vm, tx); !ok {
			return
		}
	}
	s.render(w, r, status, vcodigo.ReplaceView(vm))
}

func (s *Server) replacePost(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	ctx := r.Context()
	vm, err := s.replacePage(ctx, ref, &u, readReplaceForm(r.PostFormValue))
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	if r.PostFormValue("accion") == "proponer" {
		vm.Direct = false
	}
	vm.Motive, vm.Notes = strings.TrimSpace(r.PostFormValue("motivo")), strings.TrimSpace(vbase.ToLF(r.PostFormValue("notas")))
	motive := vm.Motive
	seen, err := strconv.ParseUint(r.PostFormValue("visto"), 10, 63)
	if err != nil || seen == 0 {
		s.fail(w, r, http.StatusBadRequest, textos.CodigoEditarMiraOtraVez.T(ctx), textos.CodigoEditarFaltaPrevia.T(ctx))
		return
	}
	plan, lim, status, ok := s.replaceFill(w, r, ref, &vm, seen) // lo que se confirma se calcula sobre lo que se vio
	if !ok {
		return
	}
	vm.Allowed, vm.Replace = r.PostForm["secreto"], r.PostForm["reemplazar"]
	vm.Clobber = vm.Replace
	chosen := r.PostForm["archivo"]
	for i := range vm.Files {
		vm.Files[i].Chosen = slices.Contains(chosen, vm.Files[i].Path)
	}
	again := func(status int, msg string) {
		vm.Alert = msg
		s.render(w, r, status, vcodigo.ReplaceView(vm))
	}
	switch {
	case !vm.Previewed:
		s.render(w, r, status, vcodigo.ReplaceView(vm))
		return
	case vm.Incomplete != "":
		again(http.StatusUnprocessableEntity, textos.CodigoEditarListaIncompleta.T(ctx))
		return
	case len(chosen) == 0:
		again(http.StatusUnprocessableEntity, textos.CodigoEditarMarcaUno.T(ctx))
		return
	}
	if msg := checkEditMotiveIn(ctx, editForm{Motive: motive}, !vm.Direct); msg != "" {
		again(http.StatusUnprocessableEntity, msg)
		return
	}
	// La lista de arriba está completa: lo marcado sale de ella, sin buscar otra vez.
	plan.Files = slices.DeleteFunc(plan.Files, func(f reemplazo.File) bool { return !slices.Contains(chosen, f.Path) })
	plan.Matches = 0
	for _, f := range plan.Files {
		plan.Matches += f.Matches
	}
	if len(plan.Files) != len(chosen) {
		again(http.StatusConflict, textos.CodigoEditarConfirmaOtraVez.T(ctx))
		return
	}
	if save, _ := s.edicion.limiters(); !save.allow(u.ID.String()) { // el mismo tope que los demás guardados de la web
		again(http.StatusTooManyRequests, overRate(w, r, save, u.ID.String(), vcodigo.EditSaves))
		return
	}
	req := escritura.Request{Base: plan.Tx, Motive: motive, Notes: vm.Notes, Changes: plan.Changes(),
		Task: "Buscar y reemplazar desde la web", Origin: fmt.Sprintf("Buscar y reemplazar desde la web de jighub: %s, calculado sobre @%d.", vbase.Plural(plan.Matches, "coincidencia", "coincidencias"), plan.Tx)} // idioma: no
	req.AllowSecrets, req.Replace = vm.Allowed, vm.Replace // una a una: una ruta que no se confirmó no entra
	res, err := s.saveRequest(ctx, ref, u, req, lim, vm.Direct)
	if err != nil {
		var no *escritura.Refusal
		var full *quota.Exceeded
		switch {
		case errors.As(err, &no):
			vm.Problems = no.ProblemsIn(r.Context())
			msg := no.MsgIn(r.Context())
			if no.Code == "likely_clobber" {
				vm.Clobber = no.Paths
				msg = textos.CodigoEditarQuitaCasiTodo.T(ctx)
			}
			again(no.Status, msg)
		case errors.As(err, &full):
			again(http.StatusRequestEntityTooLarge, textos.CodigoEditarNadaEscrito.T(ctx, idioma.Mensaje(ctx, full)))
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
	s.webChangeDone(w, r, ref, u, out, webChange{Action: "code.replace", What: motive,
		Detail: map[string]any{"files": len(plan.Files), "matches": plan.Matches, "base": plan.Tx}, Flash: "edit-entro"})
}
