package deployments

// Qué hay puesto en cada sitio en todos los proyectos que alguien puede ver: la vista de la organización.

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// MaxAcross es cuántos entornos se enseñan de una vez.
const MaxAcross = 500

// OrgEnvironment es un entorno de un proyecto, resumido.
type OrgEnvironment struct {
	Project    store.Project
	Name, URL  string
	Tx         uint64 // lo puesto; 0 si nada
	At         time.Time
	By         string
	Waiting    int    // pedidos que esperan visto bueno
	Running    uint64 // el @N en curso; 0 si ninguno
	Locked     bool
	LockReason string
}

// Across son los entornos de los proyectos de esa lista que actor puede ver, por proyecto y en el orden de cada uno.
// truncated dice que hay más.
func (s *Service) Across(ctx context.Context, actor authz.Actor, projects []store.Project) (list []OrgEnvironment, truncated bool, err error) {
	byID := map[uuid.UUID]store.Project{}
	var ids []uuid.UUID
	for _, p := range projects {
		if s.CanView(ctx, actor, p) {
			byID[p.ID] = p
			ids = append(ids, p.ID)
		}
	}
	if len(ids) == 0 {
		return nil, false, nil
	}
	rows, err := s.q.ListEnvironmentsAcross(ctx, store.ListEnvironmentsAcrossParams{ProjectIds: ids, MaxRows: MaxAcross + 1})
	if err != nil {
		return nil, false, err
	}
	if len(rows) > MaxAcross {
		rows, truncated = rows[:MaxAcross], true
	}
	for _, r := range rows {
		e := OrgEnvironment{Project: byID[r.ProjectID], Name: r.Name, URL: r.Url, Tx: uint64(r.Tx), By: r.RequestedBy,
			Waiting: int(r.Waiting), Running: uint64(r.Running), Locked: r.LockedAt.Valid, LockReason: r.LockReason}
		if r.FinishedAt.Valid {
			e.At = r.FinishedAt.Time
		}
		list = append(list, e)
	}
	// Estable: dentro de cada proyecto queda el orden de sus entornos.
	slices.SortStableFunc(list, func(a, b OrgEnvironment) int { return strings.Compare(a.Project.Slug, b.Project.Slug) })
	return list, truncated, nil
}
