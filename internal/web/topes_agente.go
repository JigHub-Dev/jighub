package web

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/horario"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/live"
	"jighub/internal/notify"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/topesagente"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/webhooks"
)

// Topes por agente en la web (docs/diseno/TOPES-DE-AGENTES.md): se ven y se cambian en la página del agente, solo quien lo
// gestiona (loadAgent: authz.AgentManage, una persona con sesión). Ningún token lleva ese permiso: un agente no se los cambia.

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		for _, base := range []string{"/ajustes/agentes/{handle}", "/orgs/{org}/agentes/{handle}"} {
			g.HandleFunc("POST "+base+"/topes", s.acct(s.agentLimitsSave))
			g.HandleFunc("POST "+base+"/topes/reanudar", s.acct(s.agentLimitsResume))
		}
	})
	vbase.AuditText(audit.AgentLimitsSet, textos.OrgEAudCambioTopes)
	vbase.AuditText(audit.AgentResumed, textos.OrgEAudReanudoParado)
}

// wireAgentLimits arma el servicio, lo pone en la puerta de entrada y en lo que jighub hace entrar, y conecta la API. Va
// después de wireClaves: envuelve su guardia.
func (s *Server) wireAgentLimits() {
	s.agentLimits = &topesagente.Service{Q: s.q}
	s.agentLimits.OnStop = func(ctx context.Context, project uuid.UUID, agent store.User, st topesagente.State, at time.Time) {
		x := webhooks.AgentStop{Agent: &agent.ID, Reason: webhooks.StopPerHour, Key: at.UTC().Format("2006010215")}
		if st.Big != nil {
			x = webhooks.AgentStop{Agent: &agent.ID, Reason: webhooks.StopMaxFiles, Tx: st.Big.Tx, Key: strconv.FormatUint(st.Big.Tx, 10)}
		}
		s.bridge.AgentStopped(ctx, project, x)
	}
	s.exch.Frenos = append(s.exch.Frenos, s.agentLimits.Freno())
	s.exch.OnMint = s.agentLimits.Signed
	s.exch.Caps = s.agentLimits.TokenCaps
	if s.jd != nil {
		s.agentLimits.Jig = s.jd
		s.jd.Guard = entryGuard{s: s, next: s.jd.Guard}
		s.jd.Hold = s.holdAgentSlot
	}
	s.api.SetAgentLimits(s.agentLimits)
}

// watchAgentLimits avisa cuando un cambio que entró deja parado a su agente.
func (s *Server) watchAgentLimits(h *notify.Hub, w *live.Watcher) {
	if h != nil {
		s.agentLimits.Hub = h
	}
	if w != nil {
		w.OnLand, s.agentLimits.IndexCurrent = s.agentLimits.OnLand, w.IndexCurrent
	}
}

// entryGuard aplica la puerta a lo que jighub hace entrar por su cuenta (web, API, MCP, propuestas): ahí el token no pasa por
// el intercambio, y ahí sí se puede negar un cambio antes de que entre.
type entryGuard struct {
	s    *Server
	next jigd.Guard
}

func (g entryGuard) CheckLand(ctx context.Context, in jigd.LandInput) error {
	if err := g.s.entryAllowed(ctx, in.Project, in.Trunk, len(in.Files)); err != nil {
		return err
	}
	if g.next == nil {
		return nil
	}
	return g.next.CheckLand(ctx, in)
}

func (g entryGuard) CheckGraft(ctx context.Context, in jigd.GraftInput) error {
	if err := g.s.entryAllowed(ctx, in.Project, in.Trunk, 0); err != nil {
		return err
	}
	if g.next == nil {
		return nil
	}
	return g.next.CheckGraft(ctx, in)
}

// holdAgentSlot es jigd.Client.Hold: aparta el sitio de un agente con tope mientras jig une su cambio.
func (s *Server) holdAgentSlot(ctx context.Context, jigdProject string) (func(), error) {
	actor, ok := authz.ActorFrom(ctx)
	if !ok || actor.Kind != "agent" {
		return func() {}, nil
	}
	release, why, err := s.agentLimits.Hold(ctx, actor.ID, actor.Handle, jigdProject)
	if err != nil {
		return nil, err
	}
	if why != "" {
		return nil, &jigd.ClosedGate{Motivo: why}
	}
	return release, nil
}

// entryAllowed dice si quien escribe puede entrar `files` archivos en el tronco principal. Lo que va al tronco de una
// propuesta no cuenta: todavía no entró nada en el proyecto.
func (s *Server) entryAllowed(ctx context.Context, jigdProject, trunk string, files int) error {
	actor, ok := authz.ActorFrom(ctx)
	if !ok || actor.IsAnonymous() || trunk != "" && trunk != "principal" {
		return nil
	}
	projects, err := s.q.ListProjectsByJigdName(rls.Maintenance(ctx, "puerta de entrada: de qué proyecto es"), jigdProject) // idioma: no
	if err != nil {
		return err
	}
	for _, p := range projects {
		if v := s.exch.PuedeEntrar(ctx, actor, p); v != nil {
			// El veto no dice de qué freno es: el del horario se mira aparte para decirlo fuera (webhooks).
			if actor.Kind == "agent" {
				if closed, err := horario.Check(ctx, s.q, actor.ID, s.agentLimits.Clock()); err == nil && closed != nil {
					s.bridge.AgentOffHours(ctx, p.ID, actor.ID, closed.Until)
				}
			}
			return &jigd.ClosedGate{Motivo: v.Motivo}
		}
	}
	if actor.Kind != "agent" {
		return nil
	}
	now := s.agentLimits.Clock()
	st, err := s.agentLimits.State(ctx, actor.ID, actor.Handle, now)
	if err != nil {
		return err
	}
	if st.MaxFiles == 0 || files <= st.MaxFiles {
		return nil
	}
	why := textos.OrgECambioMayorQueTope.T(idioma.Con(ctx, string(idioma.ES)), files, st.MaxFiles) // lo recibe jig
	if agent, err := s.q.GetUser(ctx, actor.ID); err == nil {                                      // como mucho un aviso por hora de reloj
		var to []uuid.UUID
		if agent.ResponsibleUserID != nil {
			to = append(to, *agent.ResponsibleUserID)
		}
		lc := s.taskLang(ctx, to)
		s.agentLimits.Tell(ctx, agent, textos.OrgEIntentoCambioMayor.T(lc, agent.Handle), textos.OrgECambioMayorQueTope.T(lc, files, st.MaxFiles), "rechazo:"+now.UTC().Format("2006010215"))
	}
	return &jigd.ClosedGate{Motivo: why}
}

func (s *Server) agentLimitsVM(ctx context.Context, a store.User) vbase.AgentLimitsVM {
	s.agentLimits.Forget(a.ID) // la página enseña lo de ahora
	st, err := s.agentLimits.State(ctx, a.ID, a.Handle, s.agentLimits.Clock())
	return vbase.AgentLimitsVM{State: st, Failed: err != nil}
}

// limitField lee un número de los topes; vacío es «sin tope».
func limitField(r *http.Request, name string) (int, error) {
	raw := strings.TrimSpace(r.PostFormValue(name))
	if raw == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		return 0, topesagente.ErrRange
	}
	return n, nil
}

func (s *Server) agentLimitsSave(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	a, base, ok := s.loadAgent(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	perHour, errHour := limitField(r, "por_hora")
	maxFiles, errFiles := limitField(r, "archivos")
	err := errors.Join(errHour, errFiles)
	if err == nil {
		err = s.agentLimits.Save(r.Context(), a.ID, u.ID, topesagente.Limits{PerHour: perHour, MaxFiles: maxFiles})
	}
	if errors.Is(err, topesagente.ErrRange) {
		s.finish(w, r, base, errString(vbase.Capitalize(topesagente.RangeText(r.Context()))+"."), "")
		return
	}
	msg := textos.OrgETopesGuardados.T(r.Context())
	if perHour == 0 && maxFiles == 0 {
		msg = textos.OrgESinTopesAgente.T(r.Context())
	}
	if err == nil {
		s.audit.Log(r.Context(), audit.Event{OrgID: a.ResponsibleOrgID, Action: audit.AgentLimitsSet, ResourceKind: "agent", ResourceID: a.Handle, IP: c.IP,
			Detail: map[string]any{"cambios_por_hora": perHour, "archivos_por_cambio": maxFiles}}.By(c.Actor))
	}
	s.finish(w, r, base, err, msg)
}

func (s *Server) agentLimitsResume(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	a, base, ok := s.loadAgent(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	err := s.agentLimits.Resume(r.Context(), a.ID)
	if err == nil {
		s.audit.Log(r.Context(), audit.Event{OrgID: a.ResponsibleOrgID, Action: audit.AgentResumed, ResourceKind: "agent", ResourceID: a.Handle, IP: c.IP}.By(c.Actor))
		s.bridge.AgentStateChanged(r.Context(), webhooks.AgentState{Agent: &a.ID, Resumed: true, Reason: webhooks.ResumeLimit, By: c.Actor.ID})
	}
	s.finish(w, r, base, err, textos.OrgEAgenteReanudado.T(r.Context()))
}
