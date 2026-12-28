package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"jighub/internal/approvals"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/tapado"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vrevision"
)

func (s *Server) approvals(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	vm, ok := s.approvalsVM(w, r, ref, u)
	if ok {
		if kind, text := s.avisoTake(w, r); text != "" { // una decisión que no entró (decideApproval)
			vm.Flash, vm.FlashKind = text, kind
		}
		s.render(w, r, http.StatusOK, vrevision.ApprovalsPage(vm))
	}
}

func (s *Server) approvalsFragment(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	vm, ok := s.approvalsVM(w, r, ref, u)
	if ok {
		s.fragment(w, r, http.StatusOK, vrevision.ApprovalsLive(vm))
	}
}

func (s *Server) approvalsVM(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) (vrevision.ApprovalsVM, bool) {
	ctx := r.Context()
	pg, err := s.projectPage(ctx, ref, u, "aprobaciones", textos.BarraAprobaciones.T(ctx), vbase.Crumb{Label: textos.BarraAprobaciones.T(ctx)})
	if err != nil {
		s.jigdFail(w, r, err)
		return vrevision.ApprovalsVM{}, false
	}
	s.touch(ref)
	p := ref.Project
	vm := vrevision.ApprovalsVM{Page: pg, Outsider: !s.isMember(ctx, ref.Project, u), Result: r.URL.Query().Get("r")}
	// Las aprobaciones de zona solo las ven los miembros (COMUNIDAD §7): un anónimo no ve ni cuántas hay.
	if u == nil {
		return vm, true
	}
	list, err := memo(s.cache, "approvals:"+s.llave(ctx, p), 3*time.Second, func() ([]jigd.Approval, error) { return s.jd.Approvals(ctx, p.JigdProject) })
	if err != nil {
		s.jigdFail(w, r, err)
		return vrevision.ApprovalsVM{}, false
	}
	if pol, err := memo(s.cache, "policy:"+s.ambito(ctx, p), 30*time.Second, func() (jigd.ApprovalPolicy, error) { return s.jd.ApprovalPolicy(ctx, p.JigdProject) }); err == nil {
		vm.Policy = &pol
	}
	actor := actorOf(u)
	vm.CanApprove = actor.IsHuman() && s.authz.Can(ctx, actor, authz.ProjectApprove, authz.ProjectRes(p))
	others, err := memo(s.cache, "approvals:"+s.llave(ctx, p)+":otros", 3*time.Second, func() ([]approvals.Held, error) { return approvals.Others(ctx, s.jd, p.JigdProject) })
	if err != nil {
		s.logErr(r, err)
		vm.Incomplete = true
	}
	held := make([]approvals.Held, 0, len(list)+len(others))
	for _, a := range list {
		held = append(held, approvals.Held{Approval: a})
	}
	held = append(held, others...)
	rule := approvals.Service{Q: s.q, Authz: s.authz, JD: s.jd}
	for _, h := range held {
		a := h.Approval
		row := approvalRowOf(a)
		row.Trunk = h.Trunk
		tctx := jigd.WithTrunk(ctx, h.Trunk)
		st, err := rule.Standing(tctx, p, actor, a)
		row.Mine = st.Own || err != nil // ante la duda, sin botones
		if row.Mine {
			row.Withdraw, _ = rule.CanWithdraw(tctx, p, actor, a) // ante la duda, no
		}
		if st.Own && err == nil && a.Pending() {
			s.suggesterRow(tctx, p, actor, rule, a, &row)
		}
		switch {
		case a.Pending():
			vm.Counts.Pending++
			vm.Pending = append(vm.Pending, row)
		default:
			row.FillDecision()
			if a.State == "approved" || a.State == "landed" {
				vm.Counts.Approved++
			} else {
				vm.Counts.Blocked++
			}
			vm.Decided = append(vm.Decided, row)
		}
	}
	// Lo retenido no está en el tronco: si es la unión de una propuesta, se ve en ella; si no, en lo que jig dé de la retención.
	if len(vm.Pending) > 0 && !vm.Outsider {
		waiting, err := s.q.ListPendingProposals(ctx, p.ID)
		if err != nil {
			s.logErr(r, err)
		}
		for i := range vm.Pending {
			for _, pr := range waiting {
				// El número que jighub apunta en la propuesta es de principal: cada tronco numera las suyas.
				if vm.Pending[i].Trunk == "" && pr.PendingApproval != nil && *pr.PendingApproval == vm.Pending[i].ID {
					vm.Pending[i].Proposal = int(pr.Number)
				}
			}
		}
	}
	if !vm.Outsider {
		for i := range vm.Pending {
			if vm.Pending[i].Proposal == 0 {
				vm.Pending[i].Visible = s.heldVisible(ctx, p, vm.Pending[i].Trunk, vm.Pending[i].ID)
			}
		}
	}
	rowMotive := func(r *vrevision.ApprovalRow) *string { return &r.Motive }
	s.titleMotives(ctx, p.ID, append(motiveFields(vm.Pending, rowMotive), motiveFields(vm.Decided, rowMotive)...)...)
	sort.SliceStable(vm.Pending, func(i, j int) bool { return vm.Pending[i].At.Before(vm.Pending[j].At) })
	sort.SliceStable(vm.Decided, func(i, j int) bool { return vm.Decided[i].At.After(vm.Decided[j].At) })
	return vm, true
}

// taskRef es el identificador que jig pone al final de la tarea de un land retenido; a quien mira no le dice nada.
var taskRef = regexp.MustCompile(` \[\d{10,}-\d+\]$`)

func taskShown(task string) string { return taskRef.ReplaceAllString(task, "") }

// approvalRowOf arma lo de una aprobación que no depende de quien mira: fecha, zonas y rutas que la dispararon.
func approvalRowOf(a jigd.Approval) vrevision.ApprovalRow {
	a.Motive, a.Task = tapado.Texto(a.Motive), tapado.Texto(taskShown(a.Task))
	row := vrevision.ApprovalRow{Approval: a}
	if a.CreatedMs > 0 {
		row.At = time.UnixMilli(a.CreatedMs)
	}
	row.ZoneNames = a.Zones()
	for _, r := range a.Reasons {
		row.Matched = append(row.Matched, r.MatchedPaths...)
		row.MoreMatched += r.Omitted
	}
	return row
}

// decideApproval aprueba o rechaza una aprobación de zona. La regla (persona con permiso de aprobar, ni autora ni responsable,
// estado fresco de jigd, auditoría) está en internal/approvals, la misma que usa la API.
func (s *Server) decideApproval(approve bool) func(http.ResponseWriter, *http.Request, vbase.ProjectRef, *store.User) {
	return func(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
		if u == nil {
			s.toLogin(w, r)
			return
		}
		back := ref.Base() + "/aprobaciones"
		svc := approvals.Service{Q: s.q, Authz: s.authz, JD: s.jd, OnDecided: s.approvalDecided}
		if s.props != nil {
			svc.Gate = s.props.BeforeApproval
		}
		ctx := jigd.WithTrunk(r.Context(), strings.TrimSpace(r.PostFormValue("destino"))) // vacío es principal
		res, err := svc.Decide(ctx, actorOf(u), ref.Project, r.PathValue("id"), approve, r.PostFormValue("motivo"), clientIP(r))
		var stale *approvals.StaleError
		if err == nil || errors.As(err, &stale) {
			s.cache.drop("approvals:" + jigKey(ref.Project))
		}
		volver := func(code, kind string, msg idioma.Texto) {
			// La página de aprobaciones dice lo que pasó con ?r=; quien decidió desde Inicio no la ve y lo lee en la cookie.
			if _, ok := desdeInicio(r); ok {
				s.avisoSet(w, kind, msg.T(ctx))
			}
			http.Redirect(w, r, back+"?r="+code, http.StatusSeeOther)
		}
		switch {
		case errors.Is(err, approvals.ErrForbidden):
			s.failKept(w, r, back, http.StatusForbidden, textos.RevisionAgentesAprobNoPuedesDecidir.T(ctx), textos.RevisionAgentesAprobDecideOtro.T(ctx))
		case errors.Is(err, approvals.ErrOwnChange):
			s.failKept(w, r, back, http.StatusForbidden, textos.RevisionAgentesAprobNoPropio.T(ctx), vbase.Capitalize(idioma.Mensaje(ctx, err))+".")
		case stale != nil:
			s.failKept(w, r, back, http.StatusConflict, textos.RevisionAgentesAprobNoEntro.T(ctx), vbase.Capitalize(stale.Mensaje(ctx))+".")
		case errors.Is(err, approvals.ErrBusy):
			s.failKept(w, r, back, http.StatusConflict, textos.RevisionAgentesAprobPruebaOtra.T(ctx), vbase.Capitalize(idioma.Mensaje(ctx, err))+".")
		case errors.Is(err, approvals.ErrTrunkClosed):
			s.failKept(w, r, back, http.StatusConflict, textos.RevisionAgentesAprobTroncoCerrado.T(ctx), vbase.Capitalize(idioma.Mensaje(ctx, err))+".")
		case errors.Is(err, approvals.ErrReason):
			to := back + "?r=motivo"
			if vuelveConMotivo(r) { // como aviso de rechazo, para que el motivo escrito se reponga
				s.avisoSet(w, "peligro", vbase.Capitalize(idioma.Mensaje(ctx, err))+".")
				to = back
			}
			http.Redirect(w, r, to, http.StatusSeeOther)
		case errors.Is(err, approvals.ErrWithdrawn):
			volver("retirada-antes", "aviso", textos.RevisionAgentesAprobRetiradaAntes)
		case errors.Is(err, approvals.ErrDecided), errors.Is(err, approvals.ErrNotFound), err == nil && res.Repeated:
			volver("ya", "info", textos.RevisionAgentesAprobYaNoPendiente)
		case err != nil && vuelveConMotivo(r):
			s.logErr(r, err)
			title := textos.ProyectoVariosNoSeHizo
			if jigd.MaybeDone(err) {
				title = textos.ProyectoVariosNoSabemosSiSeHizo
			}
			s.failKept(w, r, back, http.StatusBadGateway, title.T(ctx), jigd.PlainIn(ctx, err))
		case err != nil:
			s.jigdFail(w, r, err)
		case approve:
			volver("aprobada", "ok", textos.RevisionAgentesAprobHechaAprobada)
		default:
			http.Redirect(w, r, back+"?r=rechazada", http.StatusSeeOther)
		}
	}
}

// withdrawApproval retira lo retenido, para desatascarlo. Quién puede está en
// internal/approvals. El campo `propuesta` devuelve a la página de esa propuesta.
func (s *Server) withdrawApproval(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if u == nil {
		s.toLogin(w, r)
		return
	}
	s.withdraw(w, r, ref, u, r.PathValue("id"), 0)
}

// withdrawProposal es «Retirar esta versión» desde la propuesta: la ruta no lleva el número de la aprobación, que quien no es
// miembro no ve (authz.MembersOnly).
func (s *Server) withdrawProposal(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if u == nil {
		s.toLogin(w, r)
		return
	}
	pr, ok := s.propLoad(w, r, ref)
	if !ok {
		return
	}
	s.withdraw(w, r, ref, u, pr.PendingApproval, pr.Number)
}

// withdraw retira la aprobación id y vuelve a la propuesta n o, con 0, a «Aprobaciones».
func (s *Server) withdraw(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User, id string, n int) {
	back := ref.Base() + "/aprobaciones"
	if n > 0 {
		back = ref.Base() + "/propuestas/" + strconv.Itoa(n)
	}
	svc := approvals.Service{Q: s.q, Authz: s.authz, JD: s.jd, OnDecided: s.approvalDecided}
	ctx := r.Context()
	if n == 0 { // las de una propuesta son de principal
		ctx = jigd.WithTrunk(ctx, strings.TrimSpace(r.PostFormValue("destino")))
	}
	res, err := svc.Withdraw(ctx, actorOf(u), ref.Project, id, clientIP(r))
	switch {
	case errors.Is(err, approvals.ErrNotYours):
		s.fail(w, r, http.StatusForbidden, textos.RevisionAgentesAprobNoPuedesRetirar.T(ctx), vbase.Capitalize(idioma.Mensaje(ctx, err))+".")
		return
	case errors.Is(err, approvals.ErrTrunkClosed):
		s.fail(w, r, http.StatusConflict, textos.RevisionAgentesAprobTroncoCerrado.T(ctx), vbase.Capitalize(idioma.Mensaje(ctx, err))+".")
		return
	case errors.Is(err, approvals.ErrDecided):
		if n > 0 {
			s.setFlash(w, "prop-tarde")
		} else {
			back += "?r=tarde"
		}
	case errors.Is(err, approvals.ErrNotFound), err == nil && res.Repeated:
		if n <= 0 {
			back += "?r=ya"
		}
	case err != nil:
		s.jigdFail(w, r, err)
		return
	case n > 0:
		s.setFlash(w, "prop-retirada")
	default:
		back += "?r=retirada"
	}
	// La propuesta deja de esperar ahora, no en el siguiente paso del vigilante.
	s.cache.drop("approvals:" + jigKey(ref.Project))
	if err := s.propWatch(r.Context(), ref.Project, false); err != nil { // el Watcher lo repite al llegarle la decisión
		slog.WarnContext(r.Context(), "propuestas: poner al día tras decidir", "proyecto", ref.Project.Slug, "error", err)
	}
	http.Redirect(w, r, back, http.StatusSeeOther)
}

// approvalDecided cierra los avisos de una aprobación ya decidida.
func (s *Server) approvalDecided(ctx context.Context, p store.Project, id string) {
	if s.vivo.hub != nil {
		s.vivo.hub.Resolve(ctx, p, notify.KindApproval, id)
	}
}

// suggesterRow abre la aprobación a quien solo sugirió y no tiene a nadie más, o dice por qué todavía no (approvals.ZoneException).
// Ante un error, la fila se queda sin botones.
func (s *Server) suggesterRow(ctx context.Context, p store.Project, actor authz.Actor, rule approvals.Service, a jigd.Approval, row *vrevision.ApprovalRow) {
	x, err := rule.ZoneException(ctx, p, actor, a)
	if err != nil {
		slog.WarnContext(ctx, "no se pudo mirar quién más puede aprobar", "proyecto", p.ID, "aprobación", a.ID, "error", err)
		return
	}
	if x.Allowed {
		row.Mine, row.BySuggestion = false, true
		return
	}
	why, err := rule.Why(ctx, p, x, s.authz.Can(ctx, actor, authz.OrgRead, authz.OrgRes(p.OrgID)))
	if err == nil && why != nil {
		row.SuggesterWhy = why(ctx)
	}
}
