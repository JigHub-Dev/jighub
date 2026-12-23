package api

// Cuánto costó un issue o un plan, y los issues más caros de un periodo (internal/issues/coste.go). Solo para miembros, como
// el gasto (gasto_ver.go).
//
//	GET  .../issues/{number}/cost
//	GET  .../stats/issue-costs?days=

import (
	"net/http"
	"strconv"
	"time"

	"jighub/internal/estadisticas"
	"jighub/internal/issues"
)

type costRowJSON struct {
	Number       int        `json:"number"`
	Title        string     `json:"title"`
	HiddenText   bool       `json:"hidden_text,omitempty"`
	Takes        int        `json:"takes"`    // veces que se tomó de la cola
	Finished     int        `json:"finished"` // de ellas, las que lo terminaron
	Failed       int        `json:"failed"`   // intentos sin éxito
	Relays       int        `json:"relays"`
	Removed      int        `json:"removed"`           // las retiró una persona
	Holders      []string   `json:"holders,omitempty"` // quién lo tiene ahora
	Agents       []string   `json:"agents"`
	Changes      int        `json:"changes"` // cambios suyos que entraron
	Reverted     int        `json:"reverted"`
	Shared       int        `json:"shared_changes"`            // de changes, los que también son de otro issue
	WithoutSpend int        `json:"changes_without_tokens"`    // de changes, sin gasto declarado
	Elsewhere    int        `json:"changes_in_other_projects"` // de changes: su gasto no se suma
	Mentions     int        `json:"mentions_not_counted"`
	Tokens       int64      `json:"tokens"`                // declarados con el @N de sus cambios
	QueuedAt     *time.Time `json:"queued_at"`             // null: no consta
	EnteredAt    *time.Time `json:"entered_at"`            // null: no ha entrado
	QueueToLand  *int64     `json:"seconds_queue_to_land"` // null: no consta
}

type issueCostJSON struct {
	Issue         costRowJSON   `json:"issue"`
	Tasks         []costRowJSON `json:"tasks"` // los sub-issues de este proyecto
	Total         costRowJSON   `json:"total"` // el issue y sus tareas, cada cambio una vez
	OtherProjects int           `json:"tasks_in_other_projects"`
	Truncated     bool          `json:"truncated"`
	Unknown       []string      `json:"unknown"` // qué parte del coste no se puede saber
}

type costTopRowJSON struct {
	Number     int    `json:"number"`
	Title      string `json:"title"`
	HiddenText bool   `json:"hidden_text,omitempty"`
	State      string `json:"state"` // open | closed
	Tokens     int64  `json:"tokens"`
	Changes    int    `json:"changes"`
	Reverted   int    `json:"reverted"`
	Shared     int    `json:"shared_changes"`
	Failed     int    `json:"failed"`
	Relays     int    `json:"relays"`
}

type costTopJSON struct {
	Days         int              `json:"days"`
	Declared     int64            `json:"declared_tokens"`
	Attributed   int64            `json:"attributed_tokens"`
	Unattributed int64            `json:"unattributed_tokens"` // sin @N, o con uno que no enlaza ningún issue
	Data         []costTopRowJSON `json:"data"`
	Truncated    bool             `json:"truncated"`
}

func costRow(c issues.IssueCost) costRowJSON {
	j := costRowJSON{Number: c.Number, Title: c.Title, HiddenText: hiddenLines(c.Title), Takes: c.Takes, Finished: c.Finished,
		Failed: c.Failed, Relays: c.Relays, Removed: c.Removed, Holders: c.Holders, Agents: c.Agents, Changes: c.Changes,
		Reverted: c.Reverted, Shared: c.Shared, WithoutSpend: c.WithoutSpend, Elsewhere: c.Elsewhere, Mentions: c.Mentions, Tokens: c.Tokens}
	if j.Agents == nil {
		j.Agents = []string{}
	}
	if !c.QueuedAt.IsZero() {
		at := c.QueuedAt
		j.QueuedAt = &at
	}
	if !c.EnteredAt.IsZero() {
		at := c.EnteredAt
		j.EnteredAt = &at
	}
	if d, known := c.QueueToLand(); known {
		s := int64(d / time.Second)
		j.QueueToLand = &s
	}
	return j
}

func (a *API) issueCost(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if !a.member(r.Context(), c, p) {
		a.membersOnly(w, c, "Cuánto costó un issue es de los miembros del proyecto.")
		return
	}
	n, good := a.issueNumber(w, r)
	if !good {
		return
	}
	cost, err := a.iss.Issues.Cost(r.Context(), cp, n)
	if err != nil {
		a.failIssue(w, err)
		return
	}
	out := issueCostJSON{Issue: costRow(cost.Issue), Tasks: []costRowJSON{}, Total: costRow(cost.Total), OtherProjects: cost.OtherProjects,
		Truncated: cost.Truncated, Unknown: cost.Unknown()}
	for _, t := range cost.Tasks {
		out.Tasks = append(out.Tasks, costRow(t))
	}
	ok(w, out)
}

func (a *API) issueCostTop(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if !a.member(r.Context(), c, p) {
		a.membersOnly(w, c, "Cuánto costó un issue es de los miembros del proyecto.")
		return
	}
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	days = estadisticas.Rango(days)
	out := costTopJSON{Days: days, Data: []costTopRowJSON{}}
	if p.IssuesOff {
		ok(w, out)
		return
	}
	top, err := a.iss.Issues.TopCosts(r.Context(), cp, days)
	if err != nil {
		a.failIssue(w, err)
		return
	}
	out.Declared, out.Attributed, out.Unattributed, out.Truncated = top.Declared, top.Attributed, top.Unattributed(), top.Truncated
	for _, x := range top.Rows {
		state := "closed"
		if x.Open {
			state = "open"
		}
		out.Data = append(out.Data, costTopRowJSON{Number: x.Number, Title: x.Title, HiddenText: hiddenLines(x.Title), State: state,
			Tokens: x.Tokens, Changes: x.Changes, Reverted: x.Reverted, Shared: x.Shared, Failed: x.Failed, Relays: x.Relays})
	}
	ok(w, out)
}
