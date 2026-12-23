package web

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"jighub/internal/approvals"
	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/notify"
	"jighub/internal/store"
)

// ApprovalRow es una aprobación de zona con lo que hace falta para decidir.
type ApprovalRow struct {
	jigd.Approval
	Trunk       string // donde espera; vacío es principal
	At          time.Time
	Mine        bool // el visitante es el autor o responde en persona por el agente: no puede decidirla
	Withdraw    bool // es en parte suyo y puede escribir: puede retirarlo
	Decided     bool
	StateTxt    string
	ZoneNames   []string
	Matched     []string // rutas que dispararon la zona (hasta 12 por zona)
	MoreMatched int
	DecidedBy   string // quien decidió: la persona autenticada si la hay, si no quien lo declaró
	DecidedAt   time.Time
	Reason      string
	Proposal    int  // la propuesta cuya unión retuvo jig: en ella se ve el contenido; 0 si no viene de ninguna
	Visible     bool // jigd da el contenido de lo retenido (sin propuesta): se enlaza a sus cambios
}

// ApprovalsVM es el dato de la pantalla Aprobaciones.
type ApprovalsVM struct {
	Page
	Pending    []ApprovalRow
	Decided    []ApprovalRow
	Counts     jigd.ApprovalCounts
	Policy     *jigd.ApprovalPolicy
	CanApprove bool
	// Incomplete: no se pudieron leer las de los troncos que no son principal.
	Incomplete bool
	Outsider   bool
	Result     string // aprobada | rechazada | retirada | ya | tarde | retirada-antes | motivo (tras decidir)
}

func (s *Server) approvals(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	vm, ok := s.approvalsVM(w, r, ref, u)
	if ok {
		s.render(w, r, http.StatusOK, approvalsPage(vm))
	}
}

func (s *Server) approvalsFragment(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	vm, ok := s.approvalsVM(w, r, ref, u)
	if ok {
		s.render(w, r, http.StatusOK, approvalsLive(vm))
	}
}

func (s *Server) approvalsVM(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) (ApprovalsVM, bool) {
	ctx := r.Context()
	pg, err := s.projectPage(ctx, ref, u, "aprobaciones", "Aprobaciones", Crumb{Label: "Aprobaciones"})
	if err != nil {
		s.jigdFail(w, r, err)
		return ApprovalsVM{}, false
	}
	s.touch(ref)
	p := ref.Project
	vm := ApprovalsVM{Page: pg, Outsider: !s.isMember(ctx, ref.Project, u), Result: r.URL.Query().Get("r")}
	// Las aprobaciones de zona solo las ven los miembros (COMUNIDAD §7): un anónimo no ve ni cuántas hay.
	if u == nil {
		return vm, true
	}
	list, err := memo(s.cache, "approvals:"+jigKey(p), 3*time.Second, func() ([]jigd.Approval, error) { return s.jd.Approvals(ctx, p.JigdProject) })
	if err != nil {
		s.jigdFail(w, r, err)
		return ApprovalsVM{}, false
	}
	if pol, err := memo(s.cache, "policy:"+scopeKey(ctx, p), 30*time.Second, func() (jigd.ApprovalPolicy, error) { return s.jd.ApprovalPolicy(ctx, p.JigdProject) }); err == nil {
		vm.Policy = &pol
	}
	actor := actorOf(u)
	vm.CanApprove = actor.IsHuman() && s.authz.Can(ctx, actor, authz.ProjectApprove, authz.ProjectRes(p))
	others, err := memo(s.cache, "approvals:"+jigKey(p)+":otros", 3*time.Second, func() ([]approvals.Held, error) { return approvals.Others(ctx, s.jd, p.JigdProject) })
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
		switch {
		case a.Pending():
			vm.Counts.Pending++
			vm.Pending = append(vm.Pending, row)
		default:
			row.fillDecision()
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
	rowMotive := func(r *ApprovalRow) *string { return &r.Motive }
	s.titleMotives(ctx, p.ID, append(motiveFields(vm.Pending, rowMotive), motiveFields(vm.Decided, rowMotive)...)...)
	sort.SliceStable(vm.Pending, func(i, j int) bool { return vm.Pending[i].At.Before(vm.Pending[j].At) })
	sort.SliceStable(vm.Decided, func(i, j int) bool { return vm.Decided[i].At.After(vm.Decided[j].At) })
	return vm, true
}

// Key distingue la fila entre troncos: cada uno tiene su A1.
func (row ApprovalRow) Key() string { return approvals.Subject(row.Trunk, row.ID) }

// taskRef es el identificador que jig pone al final de la tarea de un land retenido; a quien mira no le dice nada.
var taskRef = regexp.MustCompile(` \[\d{10,}-\d+\]$`)

func taskShown(task string) string { return taskRef.ReplaceAllString(task, "") }

// approvalRowOf arma lo de una aprobación que no depende de quien mira: fecha, zonas y rutas que la dispararon.
func approvalRowOf(a jigd.Approval) ApprovalRow {
	a.Task = taskShown(a.Task)
	row := ApprovalRow{Approval: a}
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

// fillDecision completa lo de una aprobación ya decidida: el estado en palabras, quién decidió, cuándo y con qué motivo.
func (row *ApprovalRow) fillDecision() {
	row.Decided = true
	row.StateTxt = stateTxt(row.State, row.Tx)
	if d := row.Decision; d != nil {
		row.DecidedBy, row.Reason = firstNonEmpty(d.Human, d.By), d.Reason
		if approvals.Withdrawn(row.Approval) {
			row.StateTxt, row.Reason = "retirada", ""
		}
		if d.Time > 0 {
			row.DecidedAt = time.UnixMilli(d.Time)
		}
	}
}

func stateTxt(s string, tx *uint64) string {
	switch strings.ToLower(s) {
	case "approved":
		return "aprobada, entrando"
	case "landed":
		if tx != nil {
			return "aprobada, entró como @" + strconv.FormatUint(*tx, 10)
		}
		return "aprobada, entró"
	case "rejected":
		return "rechazada"
	case "blocked":
		return "bloqueada"
	}
	return s
}

// decideApproval aprueba o rechaza una aprobación de zona. La regla (persona con permiso de aprobar, ni autora ni responsable,
// estado fresco de jigd, auditoría) está en internal/approvals, la misma que usa la API.
func (s *Server) decideApproval(approve bool) func(http.ResponseWriter, *http.Request, ProjectRef, *store.User) {
	return func(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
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
		switch {
		case errors.Is(err, approvals.ErrForbidden):
			s.fail(w, r, http.StatusForbidden, "No puedes decidir esta aprobación", "Las aprobaciones de zona las decide una persona con permiso de aprobar en el proyecto.")
		case errors.Is(err, approvals.ErrOwnChange):
			s.fail(w, r, http.StatusForbidden, "No puedes decidir tu propio cambio", capitalize(err.Error())+".")
		case stale != nil:
			s.fail(w, r, http.StatusConflict, "No entró al tronco", capitalize(err.Error())+".")
		case errors.Is(err, approvals.ErrBusy):
			s.fail(w, r, http.StatusConflict, "Prueba otra vez", capitalize(err.Error())+".")
		case errors.Is(err, approvals.ErrTrunkClosed):
			s.fail(w, r, http.StatusConflict, "Ese tronco ya está cerrado", capitalize(err.Error())+".")
		case errors.Is(err, approvals.ErrReason):
			http.Redirect(w, r, back+"?r=motivo", http.StatusSeeOther)
		case errors.Is(err, approvals.ErrWithdrawn):
			http.Redirect(w, r, back+"?r=retirada-antes", http.StatusSeeOther)
		case errors.Is(err, approvals.ErrDecided), errors.Is(err, approvals.ErrNotFound), err == nil && res.Repeated:
			http.Redirect(w, r, back+"?r=ya", http.StatusSeeOther)
		case err != nil:
			s.jigdFail(w, r, err)
		case approve:
			http.Redirect(w, r, back+"?r=aprobada", http.StatusSeeOther)
		default:
			http.Redirect(w, r, back+"?r=rechazada", http.StatusSeeOther)
		}
	}
}

// withdrawApproval retira lo retenido, para desatascarlo. Quién puede está en
// internal/approvals. El campo `propuesta` devuelve a la página de esa propuesta.
func (s *Server) withdrawApproval(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if u == nil {
		s.toLogin(w, r)
		return
	}
	s.withdraw(w, r, ref, u, r.PathValue("id"), 0)
}

// withdrawProposal es «Retirar esta versión» desde la propuesta: la ruta no lleva el número de la aprobación, que quien no es
// miembro no ve (authz.MembersOnly).
func (s *Server) withdrawProposal(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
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
func (s *Server) withdraw(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User, id string, n int) {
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
		s.fail(w, r, http.StatusForbidden, "No puedes retirar este cambio", capitalize(err.Error())+".")
		return
	case errors.Is(err, approvals.ErrTrunkClosed):
		s.fail(w, r, http.StatusConflict, "Ese tronco ya está cerrado", capitalize(err.Error())+".")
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
	s.propWatch(r.Context(), ref.Project, false)
	http.Redirect(w, r, back, http.StatusSeeOther)
}

// approvalDecided cierra los avisos de una aprobación ya decidida.
func (s *Server) approvalDecided(ctx context.Context, p store.Project, id string) {
	if s.vivo.hub != nil {
		s.vivo.hub.Resolve(ctx, p, notify.KindApproval, id)
	}
}
