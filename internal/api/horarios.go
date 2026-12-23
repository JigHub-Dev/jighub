package api

import (
	"context"
	"net/http"
	"strings"
	"time"

	"jighub/internal/authz"
	"jighub/internal/horario"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// La puerta de entrada vista desde la API (tokens/puerta.go) y los horarios de agentes (docs/diseno/HORARIOS-DE-AGENTES.md).
// El horario solo se lee aquí: lo cambia una persona en la web, para que un agente con el token de su responsable no pueda
// ampliarse el suyo.

// entryGate es lo que la API le pregunta al emisor de tokens (lo cumple *tokens.Exchanger).
type entryGate interface {
	PuedeEntrar(ctx context.Context, actor authz.Actor, p store.Project) *tokens.Veto
	Vetos(ctx context.Context, actor authz.Actor, p store.Project) []tokens.Veto
	ReglasDeTroncos(ctx context.Context, actor authz.Actor, p store.Project) ([]tokens.Troncos, error)
}

// SetEntryGate engancha la puerta de entrada.
func (a *API) SetEntryGate(g entryGate) { a.gate = g }

func (a *API) registerHours() {
	a.handle("GET /api/v1/projects/{org}/{project}/land-status", a.need(a.landStatus))
	a.handle("GET /api/v1/agents/{handle}/hours", a.need(a.agentHours))
	a.handle("GET /api/v1/agents/{handle}/trunks", a.need(a.agentTrunks))
}

// canEnter corta a quien un freno no deja entrar cambios ahora. Toda ruta que entre cambios en jig la llama.
func (a *API) canEnter(w http.ResponseWriter, r *http.Request, c caller, p store.Project) bool {
	if a.gate == nil {
		return true
	}
	v := a.gate.PuedeEntrar(r.Context(), c.actor, p)
	if v == nil {
		return true
	}
	var details any
	if !v.Hasta.IsZero() {
		details = map[string]any{"until": v.Hasta.Format(time.RFC3339)}
	}
	failDetails(w, http.StatusForbidden, "cannot_land_now", v.Motivo, details)
	return false
}

type landReasonJSON struct {
	Reason string     `json:"reason"`
	Until  *time.Time `json:"until,omitempty"`
}

type landStatusJSON struct {
	CanLand bool             `json:"can_land"`
	Reasons []landReasonJSON `json:"reasons"`
	// Until es como pronto cuándo dejan de oponerse todos los motivos; falta si de alguno no se sabe.
	Until *time.Time `json:"until,omitempty"`
	// TrunkRules son los límites por tronco: con ellos `can_land` puede ser verdad y aun así haber troncos donde no.
	TrunkRules []trunkRuleJSON `json:"trunk_rules,omitempty"`
}

type trunkRuleJSON struct {
	Reason string     `json:"reason"`
	Only   []string   `json:"only,omitempty"`   // solo en estos
	Except []string   `json:"except,omitempty"` // en estos no
	Until  *time.Time `json:"until,omitempty"`
}

type agentTrunksJSON struct {
	Agent  string   `json:"agent"`
	All    bool     `json:"all"`              // sin límite
	Trunks []string `json:"trunks,omitempty"` // si no, solo en estos
}

func (a *API) landStatus(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	ctx := r.Context()
	out := landStatusJSON{Reasons: []landReasonJSON{}}
	no := func(reason string) { out.Reasons = append(out.Reasons, landReasonJSON{Reason: reason}) }
	if !a.can(ctx, c, authz.ProjectLand, p) {
		no("Esta cuenta o este token no tienen permiso para entrar cambios en este proyecto.")
	} else if !a.writesDirect(ctx, c, p) {
		no("Aquí no se entra directo: sube el cambio como propuesta.")
	}
	if p.ArchivedAt.Valid {
		no("El proyecto está archivado.")
	}
	if a.gate != nil {
		for _, v := range a.gate.Vetos(ctx, c.actor, p) {
			reason := landReasonJSON{Reason: v.Motivo}
			if !v.Hasta.IsZero() {
				reason.Until = &v.Hasta
			}
			out.Reasons = append(out.Reasons, reason)
		}
		rules, err := a.gate.ReglasDeTroncos(ctx, c.actor, p)
		if err != nil {
			no("No se pudo comprobar en qué troncos se puede entrar ahora.")
		}
		for _, t := range rules {
			rule := trunkRuleJSON{Reason: t.Motivo, Only: t.Solo, Except: t.Menos}
			if !t.Hasta.IsZero() {
				rule.Until = &t.Hasta
			}
			out.TrunkRules = append(out.TrunkRules, rule)
		}
	}
	out.CanLand = len(out.Reasons) == 0
	for _, x := range out.Reasons {
		if x.Until == nil {
			out.Until = nil
			break
		}
		if out.Until == nil || x.Until.After(*out.Until) {
			out.Until = x.Until
		}
	}
	ok(w, out)
}

type agentHoursJSON struct {
	Agent      string     `json:"agent"`
	Timezone   string     `json:"timezone,omitempty"` // sin horario no van timezone, days, from ni to
	Days       []string   `json:"days,omitempty"`     // monday … sunday
	From       string     `json:"from,omitempty"`
	To         string     `json:"to,omitempty"`
	CanWorkNow bool       `json:"can_work_now"`
	Until      *time.Time `json:"until,omitempty"` // cuándo vuelve a poder, si ahora está fuera
}

func (a *API) agentHours(w http.ResponseWriter, r *http.Request, c caller) {
	ctx := r.Context()
	if !a.d.Authz.Can(ctx, c.actor, authz.UserRead, authz.UserRes(c.actor.ID)) {
		a.deny(w, r, c, authz.UserRead, "user", c.actor.Handle)
		return
	}
	agent, err := a.d.Q.GetUserByHandle(ctx, r.PathValue("handle"))
	if err != nil || agent.Kind != "agent" || !a.seesHours(ctx, c.actor, agent) {
		fail(w, http.StatusNotFound, "not_found", "No existe ese agente o no respondes por él.")
		return
	}
	s, err := horario.Load(ctx, a.d.Q, agent.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer el horario.")
		return
	}
	out := agentHoursJSON{Agent: agent.Handle, CanWorkNow: true}
	if s != nil {
		out.Timezone, out.From, out.To = s.Zone, horario.Clock(s.From), horario.Clock(s.To)
		for i := range 7 {
			if d := time.Weekday((i + 1) % 7); s.Has(d) {
				out.Days = append(out.Days, strings.ToLower(d.String()))
			}
		}
		closed, err := s.At(time.Now())
		if err != nil {
			fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer el horario.")
			return
		}
		if closed != nil {
			out.CanWorkNow = false
			if !closed.Until.IsZero() {
				out.Until = &closed.Until
			}
		}
	}
	ok(w, out)
}

func (a *API) agentTrunks(w http.ResponseWriter, r *http.Request, c caller) {
	ctx := r.Context()
	if !a.d.Authz.Can(ctx, c.actor, authz.UserRead, authz.UserRes(c.actor.ID)) {
		a.deny(w, r, c, authz.UserRead, "user", c.actor.Handle)
		return
	}
	agent, err := a.d.Q.GetUserByHandle(ctx, r.PathValue("handle"))
	if err != nil || agent.Kind != "agent" || !a.seesHours(ctx, c.actor, agent) {
		fail(w, http.StatusNotFound, "not_found", "No existe ese agente o no respondes por él.")
		return
	}
	names, err := tokens.AgentTrunks(ctx, a.d.Q, agent.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los troncos del agente.")
		return
	}
	ok(w, agentTrunksJSON{Agent: agent.Handle, All: names == nil, Trunks: names})
}

// seesHours: el propio agente, quien responde por él o quien administra la organización responsable.
func (a *API) seesHours(ctx context.Context, actor authz.Actor, agent store.User) bool {
	switch {
	case actor.ID == agent.ID:
		return true
	case !actor.IsHuman():
		return false
	case actor.Admin || agent.ResponsibleUserID != nil && *agent.ResponsibleUserID == actor.ID:
		return true
	case agent.ResponsibleOrgID == nil:
		return false
	}
	role, err := a.d.Authz.OrgRole(ctx, actor, *agent.ResponsibleOrgID)
	return err == nil && role.AtLeast(authz.RoleMaintainer)
}

func init() {
	if pathParamDocs["handle"] == "" {
		pathParamDocs["handle"] = "Nombre de usuario de una cuenta."
	}
	docs["GET "+projectGroup+"/land-status"] = opDoc{Tag: tTronco, Summary: "Si ahora puedes entrar cambios aquí", Perm: authz.ProjectRead, Resp: landStatusJSON{},
		Desc: "De quien llama. `reasons` junta todo lo que se opone (permiso, revisión exigida, archivado, horario del agente y los demás frenos) y `until` dice como pronto cuándo vuelve a poder. No mira el socket local de una persona, que no pasa por jighub."}
	docs["GET /api/v1/agents/{handle}/hours"] = opDoc{Tag: tCuenta, Summary: "Horario de un agente", Perm: authz.UserRead, Resp: agentHoursJSON{},
		Desc: "Para el propio agente, su responsable o quien administra la organización responsable. Solo se lee: lo cambia una persona en la web."}
	docs["GET /api/v1/agents/{handle}/trunks"] = opDoc{Tag: tCuenta, Summary: "Troncos donde puede entrar un agente", Perm: authz.UserRead, Resp: agentTrunksJSON{},
		Desc: "Para el propio agente, su responsable o quien administra la organización responsable. `all` es sin límite. Solo se lee: lo cambia una persona en la web."}
}
