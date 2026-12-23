package api

// El flujo de issues de un proyecto (internal/issues/flujo.go). Solo para miembros: nombra a quien cierra.
//
//	GET  .../stats/issue-flow?days=

import (
	"net/http"
	"strconv"
	"time"

	"jighub/internal/estadisticas"
	"jighub/internal/issues"
)

type issueFlowClosedJSON struct {
	Total      int64 `json:"total"`
	Resolved   int64 `json:"resolved"`
	NotPlanned int64 `json:"not_planned"`
	Duplicate  int64 `json:"duplicate"`
	ByChange   int64 `json:"by_change"` // los cerró un cambio con `fixes`
	ByPeople   int64 `json:"by_people"`
	ByAgents   int64 `json:"by_agents"`
}

type issueFlowOpenJSON struct {
	Total      int64 `json:"total"`
	Unassigned int64 `json:"unassigned"`
	Under7     int64 `json:"under_7_days"`
	Under30    int64 `json:"from_7_to_30_days"`
	Under90    int64 `json:"from_30_to_90_days"`
	Over90     int64 `json:"over_90_days"`
}

type issueFlowTimeJSON struct {
	Count  int64  `json:"count"`
	Median *int64 `json:"median_seconds"` // null: no hay ninguno
	P90    *int64 `json:"p90_seconds"`
}

type issueFlowCloserJSON struct {
	Name     string `json:"name"`
	Agent    bool   `json:"agent"`
	Closed   int64  `json:"closed"`
	Resolved int64  `json:"resolved"`
}

type issueFlowWeekJSON struct {
	Week   string `json:"week"` // el lunes, AAAA-MM-DD (UTC)
	Opened int64  `json:"opened"`
	Closed int64  `json:"closed"`
}

type issueFlowJSON struct {
	Days       int                   `json:"days"`
	Opened     int64                 `json:"opened"`
	Closed     issueFlowClosedJSON   `json:"closed"`
	Reopened   int64                 `json:"reopened"`
	Unanswered int64                 `json:"unanswered"` // abiertos en el periodo, aún abiertos y sin respuesta de otro
	Open       issueFlowOpenJSON     `json:"open"`
	ToClose    issueFlowTimeJSON     `json:"time_to_close"`
	ToResponse issueFlowTimeJSON     `json:"time_to_first_response"`
	Closers    []issueFlowCloserJSON `json:"closers"`
	Weeks      []issueFlowWeekJSON   `json:"weeks"`
}

func issueFlowTime(t issues.FlowTimes) issueFlowTimeJSON {
	secs := func(v *float64) *int64 {
		if v == nil {
			return nil
		}
		n := int64(*v)
		return &n
	}
	return issueFlowTimeJSON{Count: t.Count, Median: secs(t.Median), P90: secs(t.P90)}
}

func (a *API) issueFlow(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if !a.member(r.Context(), c, p) {
		a.membersOnly(w, c, "El flujo de issues es de los miembros del proyecto.")
		return
	}
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	days = estadisticas.Rango(days)
	out := issueFlowJSON{Days: days, Closers: []issueFlowCloserJSON{}, Weeks: []issueFlowWeekJSON{}}
	if p.IssuesOff {
		ok(w, out)
		return
	}
	f, err := a.iss.Issues.Flow(r.Context(), cp, estadisticas.Desde(a.iss.Issues.Now(), days))
	if err != nil {
		a.failIssue(w, err)
		return
	}
	out.Opened, out.Reopened, out.Unanswered = f.Opened, f.Reopened, f.Unanswered
	out.Closed = issueFlowClosedJSON{Total: f.Resolved + f.NotPlanned + f.Duplicate, Resolved: f.Resolved, NotPlanned: f.NotPlanned,
		Duplicate: f.Duplicate, ByChange: f.ByChange, ByPeople: f.ByPeople, ByAgents: f.ByAgents}
	out.Open = issueFlowOpenJSON{Total: f.Open.Total, Unassigned: f.Open.Unassigned, Under7: f.Open.Under7, Under30: f.Open.Under30,
		Under90: f.Open.Under90, Over90: f.Open.Over90}
	out.ToClose, out.ToResponse = issueFlowTime(f.Close), issueFlowTime(f.Response)
	for _, x := range f.Closers {
		out.Closers = append(out.Closers, issueFlowCloserJSON{Name: x.Name, Agent: x.Agent, Closed: x.Closed, Resolved: x.Resolved})
	}
	for _, x := range f.Weeks {
		out.Weeks = append(out.Weeks, issueFlowWeekJSON{Week: x.Start.Format(time.DateOnly), Opened: x.Opened, Closed: x.Closed})
	}
	ok(w, out)
}
