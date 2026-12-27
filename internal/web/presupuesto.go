package web

// Presupuesto de tokens en la web (docs/diseno/PRESUPUESTO-DE-TOKENS.md): se ve en la página «Gasto de tokens» y solo aquí se
// pone, se quita y se levanta el freno: una persona con sesión y project.settings. No hay rutas de escritura en la API ni en
// MCP, así que ningún token puede.
// POST /{org}/{proj}/gasto/presupuesto · …/{id}/quitar · …/{id}/levantar

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/notify"
	"jighub/internal/parada"
	"jighub/internal/presupuesto"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/webhooks"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, _, p *http.ServeMux) {
		const b = "/{org}/{proj}/gasto/presupuesto"
		p.HandleFunc("POST "+b, s.project(s.writer(authz.ProjectSettings, s.budgetSave)))
		p.HandleFunc("POST "+b+"/{id}/quitar", s.project(s.writer(authz.ProjectSettings, s.budgetRemove)))
		p.HandleFunc("POST "+b+"/{id}/levantar", s.project(s.writer(authz.ProjectSettings, s.budgetLift)))
	})
	vbase.AuditText(audit.TokenBudgetSet, textos.RevisionUnionAudPresPuesto)
	vbase.AuditText(audit.TokenBudgetRemoved, textos.RevisionUnionAudPresQuitado)
	vbase.AuditText(audit.TokenBudgetLifted, textos.RevisionUnionAudPresLevantado)
}

// wireBudgets arma el servicio y lo pone donde frena: la puerta de entrada (entrar y lanzar tareas), las propuestas y la cola.
// Va después de wireIssues.
func (s *Server) wireBudgets() {
	s.budgets = &presupuesto.Service{Q: s.q, Maintainers: func(ctx context.Context, p store.Project) ([]uuid.UUID, error) {
		return notify.Maintainers(ctx, s.q, s.authz, p)
	}}
	s.budgets.OnStop = func(ctx context.Context, p store.Project, b store.TokenBudget) {
		s.bridge.AgentStopped(ctx, p.ID, webhooks.AgentStop{Agent: b.AccountID, Reason: webhooks.StopBudget})
	}
	s.exch.Frenos = append(s.exch.Frenos, s.budgets.Freno())
	// Un proyecto o un agente parados tampoco toman de la cola ni proponen (internal/parada).
	brake := func(ctx context.Context, project uuid.UUID, agent *uuid.UUID) error {
		if err := parada.Check(ctx, s.q, project, agent); err != nil {
			return err
		}
		return s.budgets.Check(ctx, project, agent)
	}
	s.props.Brake = brake
	s.issues.Brake = brake
	s.api.SetBudgets(s.budgets)
}

// budgetsVM pone en la página los presupuestos y si quien mira puede cambiarlos.
func (s *Server) budgetsVM(ctx context.Context, ref vbase.ProjectRef, u *store.User, vm *vbase.TokenUsageVM) error {
	var err error
	vm.Budgets, err = s.budgets.List(ctx, ref.Project)
	vm.BudgetsFailed = err != nil
	vm.CanBudget = u != nil && actorOf(u).IsHuman() && !ref.Project.ArchivedAt.Valid && s.can(ctx, u, authz.ProjectSettings, ref)
	return err
}

// budgetAnswer vuelve a la sección con un aviso.
func (s *Server) budgetAnswer(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, kind, msg string) {
	s.avisoSet(w, kind, msg)
	http.Redirect(w, r, ref.Base()+"/gasto#presupuesto", http.StatusSeeOther)
}

// budgetPerson corta a lo que no sea una persona: un freno no lo pone ni lo levanta un agente.
func (s *Server) budgetPerson(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) bool {
	if authz.ActorOf(u).IsHuman() {
		return true
	}
	s.budgetAnswer(w, r, ref, "peligro", textos.RevisionUnionPresPersona.T(r.Context()))
	return false
}

func (s *Server) budgetFailed(w http.ResponseWriter, r *http.Request, err error) {
	s.logErr(r, err)
	s.fail(w, r, http.StatusInternalServerError, textos.RevisionUnionPresNoGuardamos.T(r.Context()), textos.RevisionUnionPresFalloBase.T(r.Context()))
}

func (s *Server) budgetAudit(r *http.Request, ref vbase.ProjectRef, u store.User, action string, detail map[string]any) {
	s.audit.Log(r.Context(), audit.Event{OrgID: &ref.Project.OrgID, Action: action, ResourceKind: "project", ResourceID: ref.Project.Slug,
		Detail: detail, IP: clientIP(r)}.By(authz.ActorOf(u)))
}

// budgetNumber lee una cifra de tokens escrita a mano: admite los separadores de miles.
func budgetNumber(raw string) (int64, error) {
	return strconv.ParseInt(strings.NewReplacer(".", "", ",", "", " ", "", "_", "").Replace(strings.TrimSpace(raw)), 10, 64)
}

func (s *Server) budgetSave(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	if !s.budgetPerson(w, r, ref, u) {
		return
	}
	ctx := r.Context()
	bad := func() { s.budgetAnswer(w, r, ref, "peligro", textos.RevisionUnionPresRango.T(ctx)) }
	in := presupuesto.Input{Period: r.PostFormValue("periodo")}
	var err error
	if in.Tokens, err = budgetNumber(r.PostFormValue("tokens")); err != nil {
		bad()
		return
	}
	if raw := strings.TrimSpace(r.PostFormValue("aviso")); raw != "" {
		if in.WarnPercent, err = strconv.Atoi(raw); err != nil || in.WarnPercent < 1 {
			bad()
			return
		}
	}
	handle := strings.TrimPrefix(strings.TrimSpace(r.PostFormValue("agente")), "@")
	if handle != "" {
		agent, err := s.q.GetUserByHandle(ctx, handle)
		// Solo un agente que alcanza el proyecto: así no se avisa a quien responde por uno que no tiene nada que ver.
		if err != nil || agent.Kind != "agent" || !s.accountCan(authz.WithoutOrigin(authz.WithSession(ctx, nil)), agent, authz.ProjectRead, ref.Project.ID) {
			s.budgetAnswer(w, r, ref, "peligro", textos.RevisionUnionPresSinAgente.T(ctx))
			return
		}
		in.Agent, handle = &agent.ID, agent.Handle
	}
	err = s.budgets.Save(ctx, ref.Project, u.ID, in)
	if errors.Is(err, presupuesto.ErrRange) {
		bad()
		return
	}
	if err != nil {
		s.budgetFailed(w, r, err)
		return
	}
	s.budgetAudit(r, ref, u, audit.TokenBudgetSet, map[string]any{"agente": handle, "periodo": in.Period, "tokens": in.Tokens, "aviso": in.WarnPercent})
	s.budgetAnswer(w, r, ref, "ok", textos.RevisionUnionPresGuardado.T(r.Context()))
}

func (s *Server) budgetRemove(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	if !s.budgetPerson(w, r, ref, u) {
		return
	}
	gone, err := s.budgets.Remove(r.Context(), ref.Project, id)
	if err != nil {
		s.budgetFailed(w, r, err)
		return
	}
	if !gone {
		s.notFound(w, r)
		return
	}
	s.budgetAudit(r, ref, u, audit.TokenBudgetRemoved, map[string]any{"presupuesto": id.String()})
	s.budgetAnswer(w, r, ref, "ok", textos.RevisionUnionPresQuitado.T(r.Context()))
}

func (s *Server) budgetLift(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	if !s.budgetPerson(w, r, ref, u) {
		return
	}
	lifted, err := s.budgets.Lift(r.Context(), ref.Project, id)
	if err != nil {
		s.budgetFailed(w, r, err)
		return
	}
	if !lifted {
		s.budgetAnswer(w, r, ref, "aviso", textos.RevisionUnionPresSinFreno.T(r.Context()))
		return
	}
	s.budgetAudit(r, ref, u, audit.TokenBudgetLifted, map[string]any{"presupuesto": id.String()})
	if b, err := s.q.GetTokenBudget(r.Context(), store.GetTokenBudgetParams{ID: id, ProjectID: ref.Project.ID}); err != nil {
		s.logErr(r, err)
	} else {
		s.bridge.AgentStateChanged(r.Context(), webhooks.AgentState{Project: &ref.Project.ID, Agent: b.AccountID, Resumed: true,
			Reason: webhooks.StopBudget, By: u.ID})
	}
	s.budgetAnswer(w, r, ref, "ok", textos.RevisionUnionPresFrenoQuitado.T(r.Context()))
}
