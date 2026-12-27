package web

// Ventanas de congelación de un proyecto (docs/diseno/VENTANAS-DE-CONGELACION.md): la página donde se ven, se ponen y se
// quitan, el pase para saltárselas y el aviso de las páginas del código. Lo que de verdad frena está en congelacion_puerta.go.

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/congelacion"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		p.HandleFunc("GET /{org}/{proj}/congelacion", s.project(s.freezePage))
		p.HandleFunc("POST /{org}/{proj}/congelacion", s.project(s.freezeAdd))
		p.HandleFunc("POST /{org}/{proj}/congelacion/{id}/quitar", s.project(s.freezeEnd))
		p.HandleFunc("POST /{org}/{proj}/congelacion/{id}/pase", s.project(s.freezePass))
		p.HandleFunc("POST /{org}/{proj}/congelacion/{id}/pedir-pase", s.project(s.freezeAsk))
		p.HandleFunc("POST /{org}/{proj}/congelacion/peticiones/{id}/aprobar", s.project(s.freezeApprove))
		p.HandleFunc("POST /{org}/{proj}/congelacion/peticiones/{id}/rechazar", s.project(s.freezeReject))
	})
	vbase.AuditText(audit.FreezeCreated, textos.EntregaAAuditPusoVentana)
	vbase.AuditText(audit.FreezeEnded, textos.EntregaAAuditQuitoVentana)
	vbase.AuditText(audit.FreezePass, textos.EntregaAAuditAbrioPase)
	vbase.AuditText(audit.FreezeEntered, textos.EntregaAAuditEntroConPase)
	vbase.AuditText(audit.FreezeBlocked, textos.EntregaAAuditFreno)
	vbase.AuditText(audit.FreezeSkipped, textos.EntregaAAuditEntroCongela)
	vbase.AuditText(audit.FreezePassRequested, textos.EntregaAAuditPidioPase)
	vbase.AuditText(audit.FreezePassRejected, textos.EntregaAAuditDescartoPase)
}

// freezeInputLayouts son las formas en que un navegador manda un campo de fecha y hora.
var freezeInputLayouts = []string{"2006-01-02T15:04", "2006-01-02T15:04:05"}

// freezeTime lee lo escrito como UTC; vacío es el instante cero y lo mal escrito también devuelve false.
func freezeTime(v string) (time.Time, bool) {
	if v == "" {
		return time.Time{}, true
	}
	for _, l := range freezeInputLayouts {
		if t, err := time.Parse(l, v); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func freezeScope(ctx context.Context, trunk string) string {
	if trunk == "" {
		return textos.EntregaATodoProyecto.T(ctx)
	}
	return textos.EntregaATroncoAmbito.T(ctx, trunk)
}

func (s *Server) freezeVM(ctx context.Context, ref vbase.ProjectRef, u *store.User) (vcodigo.FreezeVM, error) {
	pg, err := s.dbPage(ctx, ref, u, "tronco", textos.EntregaACongelacion.T(ctx), vbase.Crumb{Label: textos.EntregaACongelacion.T(ctx)})
	if err != nil {
		return vcodigo.FreezeVM{}, err
	}
	pg.NoFreezeBanner = true
	vm := vcodigo.FreezeVM{Page: pg, Ref: ref, ByNetwork: s.freeze.ByNetwork, ByTrunk: s.freeze.BlocksJig(ctx, congelacion.Principal)}
	actor := actorOf(u)
	res := authz.ProjectRes(ref.Project)
	member := u != nil && s.authz.Can(ctx, actor, authz.ProjectLand, res)
	vm.Manage = u != nil && actor.IsHuman() && s.authz.Can(ctx, actor, authz.ProjectSettings, res) && !ref.Project.ArchivedAt.Valid
	windows, err := s.freeze.List(ctx, ref.Project.ID)
	if err != nil {
		return vcodigo.FreezeVM{}, err
	}
	vm.Enforced = s.freeze.Enforcement(ctx) == congelacion.ByJig
	vm.NoPasses = s.freeze.PassUseless(ctx)
	vm.ProposalsOpen = s.freeze.ProposalsOpen(ctx)
	now := s.freeze.Now()
	removing, err := s.freeze.Removing(ctx, ref.Project.ID)
	if err != nil {
		return vcodigo.FreezeVM{}, err
	}
	for _, w := range removing {
		vm.Removing = append(vm.Removing, vcodigo.FreezeRow{ID: w.ID.String(), Scope: freezeScope(ctx, w.Trunk), From: textos.EntregaACuando(ctx, w.Starts),
			Until: textos.EntregaACuando(ctx, w.Ends), Reason: w.Reason, Pending: true})
	}
	for _, w := range windows {
		row := vcodigo.FreezeRow{ID: w.ID.String(), Scope: freezeScope(ctx, w.Trunk), From: textos.EntregaACuando(ctx, w.Starts), Until: textos.EntregaACuando(ctx, w.Ends),
			Reason: w.Reason, Active: w.Active(now), Network: s.freeze.BlocksJig(ctx, w.Trunk), Weekly: w.Weekly, FromOrg: w.FromOrg}
		row.Jig, row.Pending, row.JigError = w.Jig, w.Pending, congelacion.JigErrorIn(ctx, w.JigError)
		if member { // quién puede saltársela y por qué lo hizo es de quienes meten cambios aquí
			row.By, row.Exempt = w.CreatedBy, w.ExemptHandles
			for _, p := range w.Passes {
				row.Passes = append(row.Passes, vcodigo.FreezePassRow{Handle: p.Handle, Reason: p.Reason, Until: textos.EntregaACuando(ctx, p.Expires)})
				if p.Handle == u.Handle {
					row.MyPass = textos.EntregaACuando(ctx, p.Expires)
				}
			}
			row.CanPass = !vm.NoPasses && actor.IsHuman() && w.Open(now) && slices.Contains(w.Exempt, actor.ID)
			row.CanAsk = !vm.NoPasses && actor.IsHuman() && !slices.Contains(w.Exempt, actor.ID) && row.MyPass == ""
		}
		vm.Rows = append(vm.Rows, row)
	}
	if member {
		asked, err := s.freeze.Requests(ctx, ref.Project.ID)
		if err != nil {
			return vcodigo.FreezeVM{}, err
		}
		owner := s.freeze.ManagesOrg(ctx, actor, ref.Project.OrgID)
		for _, x := range asked {
			mine := x.UserID == actor.ID
			if mine {
				for i := range vm.Rows {
					if vm.Rows[i].ID == x.Window.String() {
						vm.Rows[i].CanAsk = false
					}
				}
			}
			if !mine && !vm.Manage {
				continue
			}
			req := vcodigo.FreezeRequestRow{ID: x.ID.String(), Handle: x.Handle, Reason: x.Reason, Mine: mine, CanDecide: vm.Manage && !mine && (!x.FromOrg || owner)}
			for _, w := range windows {
				if w.ID == x.Window {
					req.Scope, req.Until = freezeScope(ctx, w.Trunk), textos.EntregaACuando(ctx, w.Ends)
				}
			}
			vm.Requests = append(vm.Requests, req)
		}
	}
	if vm.Manage && s.freeze.TrunkNames != nil {
		if names, err := s.freeze.TrunkNames(ctx, ref.Project.JigdProject); err == nil {
			for _, n := range names {
				if n != congelacion.Principal && !strings.HasPrefix(n, "propuesta/") {
					vm.Trunks = append(vm.Trunks, n)
				}
			}
		}
	}
	return vm, nil
}

func (s *Server) freezeShow(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User, status int, form vcodigo.FreezeForm, problem string) {
	vm, err := s.freezeVM(r.Context(), ref, u)
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, textos.EntregaANoLeerVentanas.T(r.Context()), textos.EntregaANoSeCambioRecarga.T(r.Context()))
		return
	}
	if kind, msg := s.avisoTake(w, r); msg != "" {
		vm.FlashKind, vm.Flash = kind, msg
	}
	vm.Form, vm.Error = form, problem
	vm.Nav = s.navAjustes(r, ref, u, "congelacion")
	s.render(w, r, status, vcodigo.FreezePageView(vm))
}

func (s *Server) freezePage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	s.freezeShow(w, r, ref, u, http.StatusOK, vcodigo.FreezeForm{}, "")
}

func (s *Server) freezeAdd(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	f := vcodigo.FreezeForm{Trunk: formVal(r, "tronco"), From: formVal(r, "desde"), Until: formVal(r, "hasta"), Reason: formVal(r, "motivo"), Exempt: formVal(r, "excepciones"), Weekly: formVal(r, "semanal") != ""}
	from, good := freezeTime(f.From)
	until, good2 := freezeTime(f.Until)
	if !good || !good2 {
		s.freezeShow(w, r, ref, u, statusRejected, f, textos.EntregaAEscribeFechas.T(r.Context()))
		return
	}
	who := strings.FieldsFunc(f.Exempt, func(x rune) bool { return x == ',' || x == ';' || unicode.IsSpace(x) })
	win, err := s.freeze.Create(r.Context(), c, ref.Project, congelacion.Input{Trunk: f.Trunk, Starts: from, Ends: until, Reason: f.Reason, Exempt: who, Weekly: f.Weekly})
	if err != nil {
		switch accounts.KindOf(err) {
		case accounts.KindForbidden:
			s.fail(w, r, http.StatusForbidden, textos.EntregaANoPuedesVentanas.T(r.Context()), textos.EntregaAMensaje(r.Context(), err))
		case 0:
			s.logErr(r, err)
			s.freezeShow(w, r, ref, u, http.StatusInternalServerError, f, textos.EntregaANoGuardoVentana.T(r.Context()))
		default:
			s.freezeShow(w, r, ref, u, statusRejected, f, textos.EntregaAMensaje(r.Context(), err))
		}
		return
	}
	msg := textos.EntregaAVentanaPuesta.T(r.Context(), textos.EntregaACuando(r.Context(), win.Ends))
	switch {
	case win.Pending:
		msg += textos.EntregaAVentanaSinJig.T(r.Context())
	case win.Jig:
		msg += textos.EntregaAVentanaConJig.T(r.Context())
	case win.Trunk != "" && !s.freeze.BlocksJig(r.Context(), win.Trunk):
		msg += textos.EntregaAVentanaSoloWeb.T(r.Context())
	}
	s.finish(w, r, ref.Base()+"/congelacion", nil, msg)
}

func (s *Server) freezeEnd(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	err = s.freeze.End(r.Context(), c, ref.Project, id)
	done := textos.EntregaAVentanaQuitada.T(r.Context())
	if err == nil {
		if left, lerr := s.freeze.Removing(r.Context(), ref.Project.ID); lerr == nil && slices.ContainsFunc(left, func(x congelacion.Window) bool { return x.ID == id }) {
			done = textos.EntregaAVentanaQuitadaJig.T(r.Context())
		}
	}
	s.finish(w, r, ref.Base()+"/congelacion", textos.EntregaAVisto(r.Context(), err), done)
}

func (s *Server) freezePass(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	pass, err := s.freeze.OpenPass(r.Context(), c, ref.Project, id, formVal(r, "motivo"))
	done := ""
	if err == nil {
		done = textos.EntregaAPaseAbierto.T(r.Context(), textos.EntregaACuando(r.Context(), pass.Expires))
		if pass.Pending {
			done += textos.EntregaAPaseSinJig.T(r.Context())
		}
	}
	s.finish(w, r, ref.Base()+"/congelacion", textos.EntregaAVisto(r.Context(), err), done)
}

// freezeAct es un formulario sobre una ventana o una petición: quién, cuál y adónde vuelve.
func (s *Server) freezeAct(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User, act func(accounts.Caller, uuid.UUID) (string, error)) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	done, err := act(c, id)
	s.finish(w, r, ref.Base()+"/congelacion", textos.EntregaAVisto(r.Context(), err), done)
}

func (s *Server) freezeAsk(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	s.freezeAct(w, r, ref, u, func(c accounts.Caller, window uuid.UUID) (string, error) {
		_, err := s.freeze.RequestPass(r.Context(), c, ref.Project, window, formVal(r, "motivo"))
		return textos.EntregaAPasePedido.T(r.Context()), err
	})
}

func (s *Server) freezeApprove(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	s.freezeAct(w, r, ref, u, func(c accounts.Caller, request uuid.UUID) (string, error) {
		pass, err := s.freeze.ApprovePass(r.Context(), c, ref.Project, request)
		if err != nil {
			return "", err
		}
		return textos.EntregaAPaseDe.T(r.Context(), pass.Handle, textos.EntregaACuando(r.Context(), pass.Expires)), nil
	})
}

func (s *Server) freezeReject(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	s.freezeAct(w, r, ref, u, func(c accounts.Caller, request uuid.UUID) (string, error) {
		return textos.EntregaAPeticionDescartada.T(r.Context()), s.freeze.RejectPass(r.Context(), c, ref.Project, request)
	})
}

// ---------- el aviso ----------

// withFreeze deja en el contexto cómo saber si hay que avisar; solo se lee si la página pinta el aviso.
func (s *Server) withFreeze(r *http.Request, ref vbase.ProjectRef) *http.Request {
	if s.freeze == nil {
		return r
	}
	read := func(ctx context.Context) *ui.Banner {
		windows, err := s.freeze.List(ctx, ref.Project.ID)
		if err != nil {
			return nil // el aviso no rompe la página; la puerta frena igual
		}
		now := s.freeze.Now()
		w, ok := congelacion.Notice(windows, now)
		if !ok {
			return nil
		}
		what := textos.EntregaAElProyectoMin.T(ctx)
		if w.Trunk != "" {
			what = textos.EntregaAElTroncoMin.T(ctx, w.Trunk)
		}
		text := textos.EntregaACongeladoBanner.T(ctx, what, textos.EntregaACuando(ctx, w.Ends), w.Reason)
		if w.Starts.After(now) {
			text = textos.EntregaASeCongelaBanner.T(ctx, textos.EntregaACuando(ctx, w.Starts), what, w.Reason)
		}
		switch {
		case w.Pending:
			text += textos.EntregaASinAplicarJig.T(ctx)
		case w.Trunk != "" && !w.Jig && !s.freeze.BlocksJig(ctx, w.Trunk):
			text += textos.EntregaAConJigNoFrena.T(ctx)
		}
		return &ui.Banner{Kind: "aviso", Text: text, Href: ref.Base() + "/congelacion", Link: textos.EntregaAVerVentana.T(ctx)}
	}
	return r.WithContext(context.WithValue(r.Context(), vbase.CtxFreeze{}, read))
}
