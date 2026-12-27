package parte

// Lo de un agente que sigue en pie: lo que entró en el periodo y nadie ha deshecho, en los proyectos donde quien pregunta hoy
// puede revertir. Solo una persona, y solo lee: revertir es lo de siempre («revertir varios», internal/revert), por tandas. El
// informe lista los últimos de cada proyecto; una noche mala entra muchos más, y aquí salen para revertirlos.

import (
	"cmp"
	"context"
	"errors"
	"math"
	"slices"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/bitacora"
	"jighub/internal/deployments"
	"jighub/internal/mensaje"
	"jighub/internal/revert"
	"jighub/internal/store"
)

const (
	// MaxStanding es cuántos cambios en pie se listan por proyecto: diez tandas.
	MaxStanding = 10 * revert.MaxBatch
	// standingScan es cuántos cambios suyos del periodo se miran por proyecto.
	standingScan = 2000
)

// ErrPeopleOnly es la respuesta a un agente que pide la lista, sea la suya o la de otro.
var ErrPeopleOnly = errors.New("Revertir lo de un agente lo pide una persona: un agente no puede.") // idioma: no

// StandingProject es lo que sigue en pie de un agente en un proyecto.
type StandingProject struct {
	Name, Path string
	Row        store.Project
	// Changes va del más nuevo al más viejo, que es el orden en que se revierte.
	Changes []Change
	// Older son los que siguen en pie y no caben en Changes; Unscanned, que hay más cambios suyos de los que se miraron.
	Older     int
	Unscanned bool
}

// Batches parte Changes en tandas de las que se revierten de una vez, la más nueva primero.
func (p StandingProject) Batches() [][]uint64 {
	txs := make([]uint64, len(p.Changes))
	for i, c := range p.Changes {
		txs[i] = c.Tx
	}
	return slices.Collect(slices.Chunk(txs, revert.MaxBatch))
}

// Standing es la lista entera.
type Standing struct {
	Agent    string
	Period   Period
	Projects []StandingProject
	// Closed son los proyectos con cambios suyos en pie donde quien pregunta hoy no puede revertir; Omitted, los que no se
	// miraron.
	Closed, Omitted int
}

// Standing dice lo que sigue en pie del agente handle, para actor. ErrPeopleOnly si actor es un agente; ErrNoAgent si el
// agente no existe o actor no puede saber nada de él.
func (s Sources) Standing(ctx context.Context, actor authz.Actor, handle string, per Period) (Standing, error) {
	out := Standing{Period: per}
	if actor.IsAnonymous() || actor.Disabled {
		return out, ErrNoAgent
	}
	if !actor.IsHuman() {
		return out, ErrPeopleOnly
	}
	agent, err := s.reportedAgent(ctx, handle)
	if err != nil {
		return out, err
	}
	out.Agent = agent.Handle
	responds, err := bitacora.Responds(ctx, s.Authz, actor, agent)
	if err != nil {
		return out, err
	}
	ids, err := s.Q.ReportAgentActivity(ctx, store.ReportAgentActivityParams{Agent: agent.ID, Since: stamp(per.Since)})
	if err != nil {
		return out, err
	}
	projects, err := s.Authz.VisibleAmong(ctx, actor, ids)
	if err != nil {
		return out, err
	}
	slices.SortFunc(projects, func(a, b store.Project) int { return strings.Compare(a.Slug, b.Slug) })

	orgs := map[uuid.UUID]string{}
	seen := 0
	for _, p := range projects {
		if p.JigdUnlinkedName != nil {
			continue
		}
		// Un fallo al comprobar el permiso es un fallo, no un «no»: la lista saldría corta sin decirlo.
		member, err := s.Authz.Membership(ctx, actor, authz.ProjectRes(p))
		if err != nil {
			return out, err
		}
		if !member {
			continue
		}
		if seen++; seen > MaxProjects {
			out.Omitted++
			continue
		}
		x, err := s.standingProject(ctx, agent, p, per)
		if err != nil {
			return out, err
		}
		if len(x.Changes) == 0 && !x.Unscanned {
			continue
		}
		land, err := s.Authz.Decide(ctx, actor, authz.ProjectLand, authz.ProjectRes(p))
		if err != nil {
			return out, err
		}
		if !land.Allowed || p.ArchivedAt.Valid {
			out.Closed++
			continue
		}
		slug, ok := orgs[p.OrgID]
		if !ok {
			org, err := s.Q.GetOrg(ctx, p.OrgID)
			if err != nil {
				return out, err
			}
			slug, orgs[p.OrgID] = org.Slug, org.Slug
		}
		x.Name, x.Path, x.Row = slug+"/"+p.Slug, "/"+slug+"/"+p.Slug, p
		out.Projects = append(out.Projects, x)
	}
	if !responds && seen == 0 {
		return out, ErrNoAgent
	}
	slices.SortFunc(out.Projects, func(a, b StandingProject) int { return cmp.Compare(a.Name, b.Name) })
	return out, nil
}

func (s Sources) standingProject(ctx context.Context, agent store.User, p store.Project, per Period) (StandingProject, error) {
	var out StandingProject
	rows, err := s.Q.ReportAgentChanges(ctx, store.ReportAgentChangesParams{ProjectID: p.ID, Agent: agent.ID,
		Since: stamp(per.Since), Until: stamp(per.Until), MaxRows: standingScan})
	if err != nil || len(rows) == 0 {
		return out, err
	}
	oldest := rows[0].Tx
	for _, c := range rows {
		oldest = min(oldest, c.Tx)
	}
	reverts, err := s.Q.RevertsFrom(ctx, store.RevertsFromParams{ProjectID: p.ID, Since: oldest})
	if err != nil {
		return out, err
	}
	for _, c := range rows {
		if deployments.Undone(reverts, uint64(c.Tx), math.MaxInt64) {
			continue
		}
		out.Changes = append(out.Changes, Change{Tx: uint64(c.Tx), Agent: agent.Handle, Motive: Line(mensaje.Titulo(c.Motive)), At: c.LandedAt.Time})
	}
	slices.SortFunc(out.Changes, func(a, b Change) int { return cmp.Compare(b.Tx, a.Tx) })
	if n := len(out.Changes); n > MaxStanding {
		out.Changes, out.Older = out.Changes[:MaxStanding], n-MaxStanding
	}
	out.Unscanned = len(rows) == standingScan
	return out, nil
}
