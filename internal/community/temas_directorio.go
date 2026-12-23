package community

// El directorio de temas (/temas): qué temas hay y cuáles se mueven. Se ordena por organizaciones distintas, no por cuántos
// proyectos se etiquetaron: llenar un tema desde un solo sitio no lo sube.

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/rls"
)

// TopicInfo es un tema del directorio.
type TopicInfo struct {
	Topic         string
	Projects      int // públicos que piden aparecer
	Organizations int // organizaciones distintas detrás de ellos
	Moving        int // de esos proyectos, los que tienen cambios en verde esta semana
	movingOrgs    int
}

// TopicDirectory son los temas: primero los que se mueven en más organizaciones, luego los de más organizaciones.
func (s *Service) TopicDirectory(ctx context.Context, limit int) ([]TopicInfo, error) {
	ctx = rls.Maintenance(ctx, "directorio de temas: solo proyectos públicos y listados")
	rows, err := s.pool.Query(ctx, `SELECT p.id, p.org_id, p.topics FROM projects p
		WHERE `+listedProject+` AND cardinality(p.topics) > 0`)
	if err != nil {
		return nil, err
	}
	type project struct {
		ID, Org uuid.UUID
		Topics  []string
	}
	projects, err := pgx.CollectRows(rows, pgx.RowToStructByPos[project])
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, len(projects))
	for i, p := range projects {
		ids[i] = p.ID
	}
	week, err := s.WeekOf(ctx, ids)
	if err != nil {
		return nil, err
	}
	found := map[string]*TopicInfo{}
	orgs, moving := map[string]map[uuid.UUID]bool{}, map[string]map[uuid.UUID]bool{}
	for _, p := range projects {
		_, moves := week[p.ID]
		for _, t := range p.Topics {
			info := found[t]
			if info == nil {
				info = &TopicInfo{Topic: t}
				found[t], orgs[t], moving[t] = info, map[uuid.UUID]bool{}, map[uuid.UUID]bool{}
			}
			info.Projects++
			orgs[t][p.Org] = true
			if moves {
				info.Moving++
				moving[t][p.Org] = true
			}
		}
	}
	out := make([]TopicInfo, 0, len(found))
	for t, info := range found {
		info.Organizations, info.movingOrgs = len(orgs[t]), len(moving[t])
		out = append(out, *info)
	}
	slices.SortFunc(out, func(a, b TopicInfo) int {
		return cmp.Or(cmp.Compare(b.movingOrgs, a.movingOrgs), cmp.Compare(b.Organizations, a.Organizations), cmp.Compare(b.Projects, a.Projects),
			strings.Compare(a.Topic, b.Topic))
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}
