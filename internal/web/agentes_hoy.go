package web

// La lista de agentes por la mañana, desde el móvil: cómo está cada uno (parado, en pausa, frenado, fuera de horario), su
// último cambio, lo revertido, el gasto de hoy y el vencimiento de sus tokens. Arriba los que necesitan a una persona. Solo
// de los que quien mira gestiona y de los proyectos que ve.

import (
	"context"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/google/uuid"

	"jighub/internal/aparatos"
	"jighub/internal/horario"
	"jighub/internal/idioma"
	"jighub/internal/presupuesto"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

const (
	agentTokenSoon = 7 * 24 * time.Hour // un token que vence antes de esto pide atención
	agentBudgetsAt = 30                 // proyectos cuyos presupuestos se miran
)

// agentsDay pone lo de hoy en las filas que quien mira gestiona, ordena primero las que piden atención y cuenta cuántas son.
func (s *Server) agentsDay(r *http.Request, u store.User, rows []vbase.AgentRow) int {
	ctx, now := r.Context(), time.Now()
	var ids []uuid.UUID
	at := map[uuid.UUID]int{}
	for i, row := range rows {
		if row.Href != "" && !row.User.DisabledAt.Valid {
			ids = append(ids, row.User.ID)
			at[row.User.ID] = i
		}
	}
	if len(ids) == 0 {
		return 0
	}
	unread := func(msg string, err error, of ...uuid.UUID) { // sin lo de hoy no es «sin novedades»
		slog.WarnContext(ctx, msg, "error", err)
		for _, id := range of {
			rows[at[id]].DayUnread = true
		}
	}
	projects, _, err := s.readableProjects(ctx, &u)
	if err != nil {
		unread("agentes: no se pudieron leer los proyectos", err, ids...)
		return 0
	}
	seen, member := make([]uuid.UUID, 0, len(projects)), []store.Project{}
	byID := make(map[uuid.UUID]store.Project, len(projects))
	for _, p := range projects {
		seen, byID[p.ID] = append(seen, p.ID), p
		if s.isMember(ctx, p, &u) {
			member = append(member, p)
		}
	}
	memberIDs := make([]uuid.UUID, len(member))
	for i, p := range member {
		memberIDs[i] = p.ID
	}
	recent, err := aparatos.New(s.pool, s.authz).Recent(ctx, ids, seen, memberIDs, now)
	if err != nil { // la lista sale igual, sin lo de hoy
		unread("agentes: no se pudo leer lo de hoy", err, ids...)
		return 0
	}
	days := make(map[uuid.UUID]*vbase.AgentDay, len(ids))
	orgs := map[uuid.UUID]string{}
	for _, id := range ids {
		row := rows[at[id]]
		x := recent[id]
		d := &vbase.AgentDay{LastTx: x.LastTx, LastAt: x.LastAt, Changes: x.Changes, Reverted: x.Reverted, Tokens: x.Tokens}
		if p, ok := byID[x.LastProject]; ok {
			d.LastProject = s.projectFullName(ctx, p, orgs)
		}
		if st, err := s.agentLimits.State(ctx, id, row.User.Handle, s.agentLimits.Clock()); err != nil {
			unread("agentes: no se pudieron leer sus topes", err, id)
		} else if st.Stopped() {
			d.Stops = append(d.Stops, st.MotivoPara(ctx))
		}
		if closed, err := horario.Check(ctx, s.q, id, now); err != nil {
			unread("agentes: no se pudo leer su horario", err, id)
		} else if closed != nil {
			d.OffHours = true
		}
		if sum := row.Summary; sum != nil {
			d.Questions = sum.Pending.Questions
			switch {
			case sum.Credentials == 0:
				d.TokenWarn = textos.CuentasEntrarAgenteSinCredencial.T(ctx)
			case !sum.ExpiresNext.IsZero() && sum.ExpiresNext.Sub(now) < agentTokenSoon:
				d.TokenWarn = textos.CuentasEntrarAgenteTokenVence.T(ctx, idioma.Dia(ctx, sum.ExpiresNext.Local()))
			}
		}
		days[id] = d
	}
	for _, p := range member[:min(len(member), agentBudgetsAt)] {
		states, err := s.budgets.List(ctx, p)
		if err != nil {
			unread("agentes: no se pudo leer un presupuesto", err, ids...)
			continue
		}
		for _, st := range states {
			if !st.Stopped() || st.Agent == nil || days[*st.Agent] == nil {
				continue
			}
			days[*st.Agent].Stops = append(days[*st.Agent].Stops, textos.CuentasEntrarAgenteFrenado.T(ctx, s.projectFullName(ctx, p, orgs),
				presupuesto.Count(st.Tokens), presupuesto.PeriodNameIn(ctx, st.Period)))
		}
	}
	n := 0
	for id, d := range days {
		rows[at[id]].Day = d
		if d.Needs() {
			n++
		}
	}
	slices.SortStableFunc(rows, func(a, b vbase.AgentRow) int {
		return vbase.NeedsRank(a) - vbase.NeedsRank(b)
	})
	return n
}

// projectFullName es «organización/proyecto»; orgs recuerda los nombres ya leídos.
func (s *Server) projectFullName(ctx context.Context, p store.Project, orgs map[uuid.UUID]string) string {
	slug, ok := orgs[p.OrgID]
	if !ok {
		o, err := s.q.GetOrg(ctx, p.OrgID)
		if err != nil {
			return ""
		}
		slug, orgs[p.OrgID] = o.Slug, o.Slug
	}
	return slug + "/" + p.Slug
}
