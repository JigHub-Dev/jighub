package notify

// Una lista de avisos pregunta por el permiso de cada proyecto que nombra. Leídos de una vez los proyectos y los roles, son las
// mismas respuestas sin unas consultas por proyecto.

import (
	"context"
	"slices"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/db"
	"jighub/internal/store"
)

// Named son los proyectos que Shows pregunta por un aviso guardado.
func Named(kind string, project *uuid.UUID, detail []byte) []uuid.UUID {
	var out []uuid.UUID
	if project != nil {
		out = []uuid.UUID{*project}
	}
	switch Kind(kind) {
	case KindPath, KindAffected, KindFollowDigest, KindDayDigest:
		out = append(out, followProjects(detail)...)
	}
	return out
}

// Load prepara el Reader para preguntar a actor por esos proyectos (authz.Tanda). Es solo para ahorrar: si no puede, o si
// después se pregunta por otro proyecto u otra persona, se lee uno por uno como sin llamarla.
func (r *Reader) Load(ctx context.Context, actor authz.Actor, projects []uuid.UUID) {
	var missing []uuid.UUID
	for _, id := range projects {
		if _, ok := r.loaded[id]; !ok && !slices.Contains(missing, id) {
			missing = append(missing, id)
		}
	}
	if len(missing) < 2 {
		return
	}
	rows, err := r.q.ListProjectsByID(ctx, missing)
	if err != nil {
		return
	}
	az, err := r.az.Tanda(ctx, actor.ID, rows)
	if err != nil {
		return
	}
	r.az = az
	if r.loaded == nil {
		r.loaded = map[uuid.UUID]store.Project{}
	}
	for _, p := range rows {
		r.loaded[p.ID] = p
	}
}

// Warm lee en una ida lo que cada organización pide antes de dejar leer (redes, acceso reforzado, SSO y rol): quien pregunta
// por una tanda lo leería una regla detrás de otra. projects son los que se van a preguntar de todos modos, de los que trajo
// Load. No decide nada ni anota rechazos: después se pregunta igual, y lo leído ya está recordado en la petición.
func (r *Reader) Warm(ctx context.Context, actor authz.Actor, projects []uuid.UUID) {
	ahead := authz.New(r.q) // sobre las consultas que recuerdan: la tanda no lee por adelantado
	var orgs []uuid.UUID
	var reads []func(context.Context) error
	for _, id := range projects {
		p, ok := r.loaded[id]
		if !ok || slices.Contains(orgs, p.OrgID) {
			continue
		}
		orgs = append(orgs, p.OrgID)
		reads = append(reads, func(ctx context.Context) error {
			ahead.Adelantar(ctx, actor, p.OrgID)
			return nil
		})
	}
	if len(reads) > 0 {
		_ = db.Juntas(ctx, reads...)
	}
}

// Loaded es el proyecto que Load ya leyó, para quien además de preguntar el permiso necesita la fila.
func (r *Reader) Loaded(id uuid.UUID) (store.Project, bool) {
	p, ok := r.loaded[id]
	return p, ok
}

func (r *Reader) project(ctx context.Context, id uuid.UUID) (store.Project, error) {
	if p, ok := r.loaded[id]; ok {
		return p, nil
	}
	return r.q.GetProjectByID(ctx, id)
}
