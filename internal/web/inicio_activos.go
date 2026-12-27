package web

import (
	"cmp"
	"context"
	"log/slog"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/notify"
	"jighub/internal/store"
)

// inicioReciente es cuánto atrás cuenta un land para que su proyecto vaya delante en Inicio.
const inicioReciente = 7 * 24 * time.Hour

// inicioCandidatos dice de projects, en una sola lectura, en cuáles puede ser miembro quien mira (como mayBeMember) y en cuáles
// ha entrado algo hace poco.
func (s *Server) inicioCandidatos(ctx context.Context, u store.User, projects []store.Project) (maybe []store.Project, moved []uuid.UUID, err error) {
	if len(projects) == 0 {
		return projects, nil, nil
	}
	ids := make([]uuid.UUID, len(projects))
	for i, p := range projects {
		ids[i] = p.ID
	}
	rows, err := s.q.ListInicioProjects(ctx, store.ListInicioProjectsParams{Ids: ids, Member: u.ID, Kind: string(notify.KindLand),
		Since: pgtype.Timestamptz{Time: time.Now().Add(-inicioReciente), Valid: true}})
	if err != nil { // sin la consulta se pregunta uno a uno, como si no existiera
		slog.WarnContext(ctx, "inicio: proyectos propios y con actividad", "error", err)
		return projects, nil, err
	}
	tied := make(map[uuid.UUID]bool, len(rows))
	for _, r := range rows {
		tied[r.ID] = r.Tied
		if r.Moved {
			moved = append(moved, r.ID)
		}
	}
	if u.IsInstanceAdmin {
		return projects, moved, nil
	}
	return slices.DeleteFunc(slices.Clone(projects), func(p store.Project) bool { return !tied[p.ID] }), moved, nil
}

// inicioDelante pone los de moved primero. Inicio solo mira a fondo los primeros (inicioProyectos para lo hecho,
// parte.MaxProjects para lo que salió mal): con más, por orden alfabético se quedaba fuera el que se estaba moviendo, también
// su reversión.
func inicioDelante(projects []store.Project, moved []uuid.UUID) []store.Project {
	last := func(p store.Project) int {
		if slices.Contains(moved, p.ID) {
			return 0
		}
		return 1
	}
	out := slices.Clone(projects)
	slices.SortStableFunc(out, func(a, b store.Project) int { return cmp.Compare(last(a), last(b)) })
	return out
}
