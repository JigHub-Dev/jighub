package api

// Lo que cada agente de la lista está haciendo ahora y lo que espera respuesta (parte de `GET /api/v1/user/agents`). No da
// nada que quien pide no vea en el enjambre de cada proyecto: solo proyectos de los que es miembro y que su token lee.

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/aparatos"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/presupuesto"
	"jighub/internal/secciones"
	"jighub/internal/store"
	"jighub/internal/vistazo"
)

const (
	agentNowProjects  = 30  // proyectos cuyas carpetas se miran; primero aquellos en que algún agente tiene rol
	agentNowFound     = 200 // entre cuántos se eligen
	agentNowQuestions = 5   // preguntas por agente; el total va en pending.questions
)

type agentWorkJSON struct {
	Project  string     `json:"project"`
	Folder   string     `json:"folder"`
	Task     string     `json:"task,omitempty"` // lo escribió el agente
	Since    *time.Time `json:"since,omitempty"`
	Last     *time.Time `json:"last_activity_at,omitempty"`
	Stalled  bool       `json:"stalled,omitempty"`
	NoSignal bool       `json:"no_signal,omitempty"`
}

type agentAskJSON struct {
	Project  string    `json:"project"`
	ID       string    `json:"id"`
	Blocked  bool      `json:"blocked,omitempty"` // no sigue hasta que le respondan
	Question string    `json:"question"`          // la escribió el agente
	AskedAt  time.Time `json:"asked_at"`
	URL      string    `json:"url"` // donde la contesta una persona
}

// agentsNow rellena `working`, `waiting_questions` y `limits_reached` de cada agente (ids y out van en el mismo orden) y apunta en
// out.Incomplete lo que no se pudo mirar.
func (a *API) agentsNow(ctx context.Context, c caller, svc *aparatos.Service, ids []uuid.UUID, out *agentListJSON) {
	if len(ids) == 0 {
		return
	}
	note := func(what string, err error) {
		slog.WarnContext(ctx, "api: agentes, sin leer", "fuente", what, "error", err)
		if !slices.Contains(out.Incomplete, what) {
			out.Incomplete = append(out.Incomplete, what)
		}
	}
	if a.agentLimits != nil { // el tope es del agente: no depende de ningún proyecto
		now := a.agentLimits.Clock()
		for i, x := range out.Agents {
			st, err := a.agentLimits.State(ctx, ids[i], x.Handle, now)
			if err != nil {
				note("los topes", err)
				break
			}
			if st.Stopped() {
				out.Agents[i].Limits = append(out.Agents[i].Limits, st.Motivo())
			}
		}
	}
	rows, err := a.d.Q.ResumeProjects(ctx, store.ResumeProjectsParams{Users: ids, MaxRows: agentNowFound})
	if err != nil {
		note("los proyectos", err)
		return
	}
	found := make([]uuid.UUID, len(rows))
	for i, r := range rows {
		found[i] = r.ID
	}
	visible, err := a.d.Authz.VisibleAmong(ctx, c.actor, found)
	if err != nil {
		note("los proyectos", err)
		return
	}
	byID := make(map[uuid.UUID]store.Project, len(visible))
	for _, p := range visible {
		byID[p.ID] = p
	}
	byHandle, byUser := map[string]int{}, map[uuid.UUID]int{}
	for i, x := range out.Agents {
		byHandle[strings.ToLower(x.Handle)], byUser[ids[i]] = i, i
	}
	orgs := map[uuid.UUID]string{}
	looked := 0
	var seen []uuid.UUID
	names := map[uuid.UUID]string{}
	for _, r := range rows { // en el orden de la consulta: primero donde alguno tiene rol
		p, found := byID[r.ID]
		if !found || p.JigdUnlinkedName != nil || p.ArchivedAt.Valid || !a.member(ctx, c, p) ||
			!a.d.Authz.Can(ctx, c.actor, authz.ProjectRead, authz.ProjectRes(p)) {
			continue
		}
		if looked == agentNowProjects {
			note("todos los proyectos (hay más de los que se miran)", nil)
			break
		}
		looked++
		slug, known := orgs[p.OrgID]
		if !known {
			org, err := a.d.Q.GetOrg(ctx, p.OrgID)
			if err != nil {
				note("las organizaciones", err)
				continue
			}
			slug, orgs[p.OrgID] = org.Slug, org.Slug
		}
		seen, names[p.ID] = append(seen, p.ID), slug+"/"+p.Slug
		a.agentsFolders(ctx, p, slug+"/"+p.Slug, byHandle, out, note)
		a.agentsQuestions(ctx, p, conv.Project{ID: p.ID, OrgID: p.OrgID, OrgSlug: slug, Slug: p.Slug}, byUser, out, note)
		a.agentsBudgets(ctx, p, slug+"/"+p.Slug, byUser, out, note)
	}
	a.agentsRecent(ctx, svc, ids, seen, names, out, note)
}

// agentsRecent apunta el último cambio, lo de las últimas 24 horas y el gasto de hoy (internal/aparatos/recientes.go).
func (a *API) agentsRecent(ctx context.Context, svc *aparatos.Service, ids, seen []uuid.UUID, names map[uuid.UUID]string, out *agentListJSON, note func(string, error)) {
	recent, err := svc.Recent(ctx, ids, seen, seen, time.Now())
	if err != nil {
		note("lo de hoy", err)
		return
	}
	for i := range out.Agents {
		x := recent[ids[i]]
		out.Agents[i].Changes24h, out.Agents[i].Reverted24h, out.Agents[i].TokensToday = x.Changes, x.Reverted, x.Tokens
		if x.LastTx > 0 {
			out.Agents[i].LastChange = &agentChangeJSON{Project: names[x.LastProject], Tx: x.LastTx, At: x.LastAt.UTC()}
		}
	}
}

// agentsBudgets apunta a quién tiene frenado un presupuesto de tokens suyo; el de todo el proyecto sale en el enjambre.
func (a *API) agentsBudgets(ctx context.Context, p store.Project, name string, byUser map[uuid.UUID]int, out *agentListJSON, note func(string, error)) {
	if a.budgets == nil {
		return
	}
	states, err := a.budgets.List(ctx, p)
	if err != nil {
		note("los presupuestos de "+name, err)
		return
	}
	for _, s := range states {
		if !s.Stopped() || s.Agent == nil {
			continue
		}
		if i, ok := byUser[*s.Agent]; ok {
			out.Agents[i].Limits = append(out.Agents[i].Limits, "Frenado en "+name+": llegó a su presupuesto de "+presupuesto.Count(s.Tokens)+
				" tokens "+presupuesto.PeriodName(s.Period))
		}
	}
}

func (a *API) agentsFolders(ctx context.Context, p store.Project, name string, byHandle map[string]int, out *agentListJSON, note func(string, error)) {
	if a.t.JD == nil {
		return
	}
	f, err := a.t.JD.Folders(ctx, p.JigdProject)
	if err != nil {
		note("las carpetas de "+name, err)
		return
	}
	// Un subagente («agente/sub») cuenta como su agente.
	mine := func(x jigd.Folder) (int, bool) {
		if x.State != "busy" || x.Agent == nil {
			return 0, false
		}
		who, _, _ := strings.Cut(*x.Agent, "/")
		i, ok := byHandle[strings.ToLower(who)]
		return i, ok
	}
	if !slices.ContainsFunc(f.Folders, func(x jigd.Folder) bool { _, ok := mine(x); return ok }) {
		return
	}
	board, err := a.t.JD.Board(ctx, p.JigdProject)
	if err != nil { // sin tablero quedan las fotos de las carpetas
		board = jigd.Board{}
	}
	signs := vistazo.Signs(f.Folders, board, time.Now())
	for _, x := range f.Folders {
		i, ok := mine(x)
		if !ok {
			continue
		}
		w := agentWorkJSON{Project: name, Folder: x.Folder}
		if x.Subtask != nil && *x.Subtask != "" {
			w.Task = *x.Subtask
		} else if x.Task != nil {
			w.Task = *x.Task
		}
		if s, busy := signs[x.Folder]; busy {
			w.Since, w.Last, w.Stalled, w.NoSignal = optionalTime(s.Since), optionalTime(s.Last), s.Stalled && !s.NoSignal, s.NoSignal
		}
		out.Agents[i].Working = append(out.Agents[i].Working, w)
	}
}

func (a *API) agentsQuestions(ctx context.Context, p store.Project, cp conv.Project, byUser map[uuid.UUID]int, out *agentListJSON, note func(string, error)) {
	if a.iss.Issues == nil || secciones.Off(p, secciones.Issues) { // las preguntas van con la sección Issues
		return
	}
	list, err := a.iss.Issues.Questions(ctx, cp, "")
	if err != nil {
		note("las preguntas de "+cp.OrgSlug+"/"+cp.Slug, err)
		return
	}
	base := strings.TrimRight(a.d.BaseURL, "/") + "/" + cp.OrgSlug + "/" + cp.Slug
	for _, q := range list {
		if q.State != issues.QuestionWaiting || q.Asker == nil {
			continue
		}
		i, ok := byUser[*q.Asker]
		if !ok || len(out.Agents[i].Asking) >= agentNowQuestions {
			continue
		}
		out.Agents[i].Asking = append(out.Agents[i].Asking, agentAskJSON{Project: cp.OrgSlug + "/" + cp.Slug, ID: q.ID.String(), Blocked: q.Blocked,
			Question: q.Text, AskedAt: q.CreatedAt.UTC(), URL: base + "/preguntas#p-" + q.ID.String()})
	}
}
