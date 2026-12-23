package api

// GET /api/v1/orgs/{org}/swarm: cómo va cada proyecto de una organización, una fila por proyecto (internal/panorama), lo mismo
// que la pantalla /orgs/{org}/enjambre. Solo los proyectos de los que quien llama es miembro.

import (
	"log/slog"
	"net/http"
	"strings"
	"time"

	"jighub/internal/community"
	"jighub/internal/panorama"
)

type orgSwarmQueueJSON struct {
	Taken     int  `json:"taken"`
	Waiting   int  `json:"waiting"`
	Exhausted int  `json:"exhausted"` // sin intentos: esperan a una persona
	Changed   int  `json:"changed"`   // cambió su texto: hay que volver a ponerlas
	Paused    bool `json:"paused,omitempty"`
}

type orgSwarmNeedsJSON struct {
	Total       int `json:"total"` // lo de abajo más lo agotado y lo cambiado de la cola
	Questions   int `json:"questions"`
	Blocked     int `json:"blocked_questions"` // de las preguntas, las que tienen parado a un agente
	Approvals   int `json:"approvals"`
	Held        int `json:"held_changes"`
	Deployments int `json:"deployments"`
	Budgets     int `json:"budgets"`
	// Las dos de abajo solo se cuentan a quien mantiene el proyecto; a los demás, cero.
	Tasks         int `json:"tasks_to_approve"`
	Contributions int `json:"held_contributions"`
}

type orgSwarmProjectJSON struct {
	Project       string     `json:"project"` // organización/proyecto
	URL           string     `json:"url"`     // su enjambre
	Trunk         string     `json:"trunk"`   // red, green, unverified o unknown (sin lectura reciente)
	Green         uint64     `json:"green,omitempty"`
	RedSince      *time.Time `json:"red_since,omitempty"`
	Incident      int64      `json:"incident,omitempty"`
	IncidentOwner string     `json:"incident_owner,omitempty"` // vacío con el tronco en rojo: nadie lo lleva
	OwnerQuiet    bool       `json:"incident_owner_quiet,omitempty"`
	Agents        int        `json:"agents_working"`
	Idle          int        `json:"agents_stalled"`
	SaysStuck     int        `json:"agents_say_stuck"`
	// StuckAgents nombra hasta cinco de los que dicen estar atascados: es su palabra.
	StuckAgents []string          `json:"stuck_agents,omitempty"`
	Halted      bool              `json:"halted,omitempty"`
	Queue       orgSwarmQueueJSON `json:"queue"`
	NeedsPerson orgSwarmNeedsJSON `json:"needs_person"`
	Attention   bool              `json:"attention"`
	TokensToday int64             `json:"tokens_today"`
	TokensWeek  int64             `json:"tokens_7_days"` // declarados por quien gasta
	ReadAt      *time.Time        `json:"read_at,omitempty"`
}

type orgSwarmJSON struct {
	Org       string                `json:"org"`
	Projects  []orgSwarmProjectJSON `json:"projects"`  // lo que pide atención, primero
	Attention int                   `json:"attention"` // cuántos la piden
	// Others: proyectos que ves y de los que no eres miembro; no salen.
	Others int `json:"others"`
}

func (a *API) registerOrgSwarm() {
	a.handle("GET /api/v1/orgs/{org}/swarm", a.need(a.orgSwarm))
}

func (a *API) orgSwarm(w http.ResponseWriter, r *http.Request, c caller) {
	com, good := a.community(w)
	if !good {
		return
	}
	org, _, good := a.orgTarget(w, r, com, c.actor, community.TieNone)
	if !good {
		return
	}
	if a.com.Pool == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "El enjambre de la organización no está disponible.")
		return
	}
	rep, err := panorama.Load(r.Context(), a.com.Pool, a.d.Authz, c.actor, org, time.Now())
	if err != nil {
		slog.ErrorContext(r.Context(), "api: enjambre de la organización", "organizacion", org.ID, "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo armar el enjambre.")
		return
	}
	ok(w, orgSwarmOf(org.Slug, strings.TrimRight(a.d.BaseURL, "/"), rep))
}

func orgSwarmOf(org, base string, rep panorama.Report) orgSwarmJSON {
	out := orgSwarmJSON{Org: org, Projects: make([]orgSwarmProjectJSON, 0, len(rep.Projects)), Attention: rep.Attention(), Others: rep.Others}
	for _, p := range rep.Projects {
		out.Projects = append(out.Projects, orgSwarmProjectJSON{
			Project: p.Path(), URL: base + "/" + p.Path() + "/enjambre", Trunk: p.Trunk, Green: p.Green, RedSince: optionalTime(p.RedSince),
			Incident: p.Incident, IncidentOwner: p.Owner, OwnerQuiet: p.OwnerQuiet, Agents: p.Agents, Idle: p.Idle,
			SaysStuck: p.SaysStuck, StuckAgents: p.StuckAgents, Halted: p.Halted,
			Queue: orgSwarmQueueJSON{Taken: p.Taken, Waiting: p.Free, Exhausted: p.Exhausted, Changed: p.Changed, Paused: p.Paused},
			NeedsPerson: orgSwarmNeedsJSON{Total: p.Waiting(), Questions: p.Questions, Blocked: p.Blocked, Approvals: p.Approvals,
				Held: p.Held, Deployments: p.Deployments, Budgets: p.Budgets, Tasks: p.Scripts, Contributions: p.Posts},
			Attention: p.Attention(), TokensToday: p.TokensToday, TokensWeek: p.TokensWeek, ReadAt: optionalTime(p.ReadAt)})
	}
	return out
}
