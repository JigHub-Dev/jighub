package api

// Los agentes de un vistazo (internal/aparatos/agentes.go). Ve los mismos que en las sesiones: la persona los suyos y los de
// las organizaciones donde es dueña, con `account.sessions`; un agente, solo a sí mismo.
//
//	GET /api/v1/user/agents[?org=slug]

import (
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/aparatos"
)

const agentsRoute = "/api/v1/user/agents"

func (a *API) registerAgentOverview() {
	a.handle("GET "+agentsRoute, a.need(a.agentOverview))
}

type agentReachJSON struct {
	Name string `json:"name"`
	Role string `json:"role"`
}

type agentPendingJSON struct {
	Issues    int `json:"issues"`
	Queue     int `json:"queue"`
	Proposals int `json:"proposals"`
	Reviews   int `json:"reviews"`
	Questions int `json:"questions"`
}

type agentSummaryJSON struct {
	Handle      string     `json:"handle"`
	DisplayName string     `json:"display_name"`
	Responsible string     `json:"responsible"` // «@persona» o la organización
	Disabled    bool       `json:"disabled"`
	PausedAt    *time.Time `json:"paused_at,omitempty"`
	HaltedAt    *time.Time `json:"halted_at,omitempty"` // parado: lo reanuda una persona en la web
	HaltReason  string     `json:"halt_reason,omitempty"`
	LastUsedAt  *time.Time `json:"last_used_at,omitempty"`
	Credentials int        `json:"credentials"` // tokens y sesiones vigentes
	// ExpiresNext es cuándo vence el primero de sus tokens vigentes.
	ExpiresNext *time.Time `json:"credentials_expire_at,omitempty"`
	// Working son sus carpetas ocupadas ahora; Asking, sus preguntas sin contestar. Solo de proyectos que quien pide ve.
	Working       []agentWorkJSON  `json:"working"`
	Asking        []agentAskJSON   `json:"waiting_questions"`
	Limits        []string         `json:"limits_reached"` // topes y presupuestos que lo tienen frenado ahora
	Organizations []agentReachJSON `json:"organizations"`
	Projects      []agentReachJSON `json:"projects"` // con un rol directo o por equipo
	Pending       agentPendingJSON `json:"pending"`
	// LastChange es su último cambio de los últimos 7 días; lo demás, de las últimas 24 horas (el gasto, de hoy en UTC).
	// Solo de los proyectos de `working`: miembros y que el token lee.
	LastChange  *agentChangeJSON `json:"last_change,omitempty"`
	Changes24h  int              `json:"changes_24h"`
	Reverted24h int              `json:"reverted_24h"`
	TokensToday int64            `json:"tokens_today"`
	// Transfer: hay una petición de traspaso de responsable sin contestar.
	Transfer *agentTransferJSON `json:"pending_transfer,omitempty"`
}

type agentChangeJSON struct {
	Project string    `json:"project"`
	Tx      int64     `json:"tx"`
	At      time.Time `json:"at"`
}

type agentTransferJSON struct {
	To        string    `json:"to"`
	ExpiresAt time.Time `json:"expires_at"`
}

func transferJSON(x aparatos.AgentSummary) *agentTransferJSON {
	if x.TransferTo == "" {
		return nil
	}
	return &agentTransferJSON{To: x.TransferTo, ExpiresAt: x.TransferUntil.UTC()}
}

type agentListJSON struct {
	Agents     []agentSummaryJSON `json:"agents"`
	Incomplete []string           `json:"incomplete,omitempty"` // lo que no se pudo mirar: puede faltar algo en `working`
}

func reachJSON(in []aparatos.Reach) []agentReachJSON {
	out := make([]agentReachJSON, 0, len(in))
	for _, x := range in {
		out = append(out, agentReachJSON{Name: x.Name, Role: string(x.Role)})
	}
	return out
}

func (a *API) agentOverview(w http.ResponseWriter, r *http.Request, c caller) {
	svc, v, good := a.sessionsViewer(w, r, c)
	if !good {
		return
	}
	agents, err := svc.Agents(r.Context(), v, strings.TrimSpace(r.URL.Query().Get("org")))
	if err != nil {
		a.accountSessionFail(w, r, err)
		return
	}
	out := agentListJSON{Agents: make([]agentSummaryJSON, 0, len(agents))}
	ids := make([]uuid.UUID, 0, len(agents))
	for _, x := range agents {
		ids = append(ids, x.ID)
		out.Agents = append(out.Agents, agentSummaryJSON{Handle: x.Handle, DisplayName: x.DisplayName, Responsible: x.Responsible,
			Disabled: x.Disabled, PausedAt: when(x.PausedAt), LastUsedAt: when(x.LastUsed), Credentials: x.Credentials,
			HaltedAt: when(x.HaltedAt), HaltReason: x.HaltReason, ExpiresNext: when(x.ExpiresNext),
			Working: []agentWorkJSON{}, Asking: []agentAskJSON{}, Limits: []string{},
			Organizations: reachJSON(x.Orgs), Projects: reachJSON(x.Projects), Transfer: transferJSON(x),
			Pending: agentPendingJSON{Issues: x.Pending.Issues, Queue: x.Pending.Queue, Proposals: x.Pending.Proposals,
				Reviews: x.Pending.Reviews, Questions: x.Pending.Questions}})
	}
	a.agentsNow(r.Context(), c, svc, ids, &out)
	w.Header().Set("Cache-Control", "no-store")
	ok(w, out)
}
