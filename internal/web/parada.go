package web

// Parar el enjambre en la web (docs/diseno/PARAR-EL-ENJAMBRE.md): para y reanuda un proyecto desde la pantalla Enjambre, y
// todos los agentes de una persona desde Ajustes. Reanudar solo está aquí, con sesión.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/webhooks"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		s.accounts.OnHalt = s.haltNotice
		s.accounts.OnAgentState = s.agentStateEvent
		p.HandleFunc("POST /{org}/{proj}/enjambre/parar", s.project(s.writer(authz.ProjectSettings, s.swarmHalt)))
		p.HandleFunc("POST /{org}/{proj}/enjambre/reanudar", s.project(s.writer(authz.ProjectSettings, s.swarmResume)))
		g.HandleFunc("POST /ajustes/agentes/parar-todos", s.acct(s.agentHaltAll))
		g.HandleFunc("POST /ajustes/agentes/reanudar-todos", s.acct(s.agentResumeAll))
		for _, base := range []string{"/ajustes/agentes/{handle}", "/orgs/{org}/agentes/{handle}"} {
			g.HandleFunc("POST "+base+"/parada", s.acct(s.agentResume))
		}
	})
	auditLabels[audit.AgentHalted] = "Paró a un agente"
	auditLabels[audit.AgentUnhalted] = "Reanudó a un agente parado"
	auditLabels[audit.SwarmHalted] = "Paró el enjambre de un proyecto"
	auditLabels[audit.SwarmResumed] = "Reanudó el enjambre de un proyecto"
}

// swarmHaltVM es el estado de parada que enseña la pantalla Enjambre.
type swarmHaltVM struct {
	Halted bool
	Reason string
	By     string
	Since  string
}

// Note dice desde cuándo, quién y por qué.
func (h swarmHaltVM) Note() string {
	note := "Desde " + h.Since
	if h.By != "" {
		note += ", por @" + h.By
	}
	note += "."
	if h.Reason != "" {
		note += " Motivo: " + h.Reason
	}
	return note
}

func (s *Server) swarmHaltState(ctx context.Context, p store.Project) swarmHaltVM {
	h, err := s.q.GetProjectHalt(ctx, p.ID)
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			slog.Warn("enjambre: no se pudo saber si está parado", "proyecto", p.Slug, "error", err)
		}
		return swarmHaltVM{}
	}
	return swarmHaltVM{Halted: true, Reason: h.Reason, By: h.ByHandle, Since: fechaHora(h.HaltedAt.Time)}
}

func (s *Server) swarmHalt(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	if !s.formOrFail(w, r) {
		return
	}
	err := s.accounts.HaltProject(r.Context(), accounts.Caller{Actor: actorOf(&u), IP: clientIP(r)}, ref.Project,
		strings.TrimPrefix(ref.Base(), "/"), formVal(r, "motivo"))
	s.finish(w, r, ref.Base()+"/enjambre", err, "Enjambre parado. Los agentes leen y preguntan, pero no entran cambios ni toman tareas.")
}

func (s *Server) swarmResume(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	err := s.accounts.ResumeProject(r.Context(), accounts.Caller{Actor: actorOf(&u), IP: clientIP(r)}, ref.Project)
	s.finish(w, r, ref.Base()+"/enjambre", err, "Enjambre reanudado.")
}

func (s *Server) agentHaltAll(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	halted, err := s.accounts.HaltAgents(r.Context(), c, formVal(r, "motivo"))
	msg := "Ningún agente nuevo que parar."
	if len(halted) > 0 {
		msg = "Parados: " + strings.Join(halted, ", ") + "."
	}
	s.finish(w, r, "/ajustes/agentes", err, msg)
}

func (s *Server) agentResumeAll(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	resumed, err := s.accounts.ResumeAgents(r.Context(), c)
	msg := "No había ningún agente parado."
	if len(resumed) > 0 {
		msg = "Reanudados: " + strings.Join(resumed, ", ") + "."
	}
	s.finish(w, r, "/ajustes/agentes", err, msg)
}

func (s *Server) agentResume(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	a, base, ok := s.loadAgent(w, r, c)
	if !ok {
		return
	}
	s.finish(w, r, base, s.accounts.ResumeAgent(r.Context(), c, a), "@"+a.Handle+" vuelve a poder actuar.")
}

// haltedCount cuenta los agentes parados que se pueden reanudar desde la lista.
func haltedCount(rows []AgentRow) int {
	n := 0
	for _, a := range rows {
		if a.Href != "" && a.User.HaltedAt.Valid {
			n++
		}
	}
	return n
}

// anyHaltable dice si queda alguno que parar.
func anyHaltable(rows []AgentRow) bool {
	for _, a := range rows {
		if a.Href != "" && !a.User.DisabledAt.Valid && !a.User.HaltedAt.Valid {
			return true
		}
	}
	return false
}

// agentStateEvent cuenta por webhook y al recoger eventos lo que se paró o vuelve (webhooks/paradas.go).
func (s *Server) agentStateEvent(ctx context.Context, n accounts.AgentStateNotice) {
	x := webhooks.AgentState{Resumed: n.Resumed, Reason: webhooks.StopHalted, By: n.By.ID}
	if n.Paused {
		x.Reason = webhooks.StopPaused
	}
	if n.Project != nil {
		x.Project = &n.Project.ID
		s.bridge.AgentStateChanged(ctx, x)
		return
	}
	for _, a := range n.Agents {
		x.Agent = &a.ID
		s.bridge.AgentStateChanged(ctx, x)
	}
}

// haltNotice avisa de lo que se acaba de parar: un proyecto, a quienes lo mantienen; unos agentes parados con un token, a
// quien responde por ellos (quien lo pulsa en la web ya lo sabe).
func (s *Server) haltNotice(ctx context.Context, n accounts.HaltNotice) {
	if s.vivo.hub == nil {
		return
	}
	ctx = otherCtx(context.WithoutCancel(ctx))
	why := ""
	if n.Reason != "" {
		why = " Motivo: " + n.Reason + "."
	}
	ev := notify.Event{Kind: notify.KindAgentLimit, Actor: n.By.Handle, Mail: notify.CatReply}
	if n.Project != nil {
		to, err := notify.Maintainers(ctx, s.q, s.authz, *n.Project)
		if err != nil {
			slog.Warn("parada: no se supo a quién avisar", "proyecto", n.Name, "error", err)
			return
		}
		ev.Project, ev.Targets, ev.Subject = *n.Project, to, "enjambre "+n.Name
		ev.Title = fmt.Sprintf("@%s paró el enjambre de %s", n.By.Handle, n.Name)
		ev.Body = "Sus agentes no entran cambios ni toman tareas hasta que una persona lo reanude." + why
		ev.Href = "/" + n.Name + "/enjambre"
	} else {
		if n.By.Token == nil {
			return
		}
		names := make([]string, 0, len(n.Agents))
		for _, a := range n.Agents {
			names = append(names, "@"+a.Handle)
		}
		ev.Targets, ev.Subject = []uuid.UUID{n.By.ID}, "agentes parados"
		ev.Title = "Se pararon tus agentes con un token"
		ev.Body = strings.Join(names, ", ") + ". No entran cambios ni toman tareas hasta que los reanudes en la web." + why
		ev.Href = "/ajustes/agentes"
	}
	if len(ev.Targets) == 0 {
		return
	}
	ev.Key = "parada:" + uuid.NewString()
	if _, err := s.vivo.hub.Publish(ctx, ev); err != nil {
		slog.Warn("parada: aviso sin publicar", "error", err)
	}
}
