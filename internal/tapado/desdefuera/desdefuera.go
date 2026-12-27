// Package desdefuera dice quién lee un proyecto sin ser miembro: a esa persona el motivo y la tarea de `jig land` le llegan con las
// claves tapadas (internal/tapado).
package desdefuera

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/db"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// es dice si actor lee el proyecto solo porque no es privado: no lo leería si lo fuera.
func es(ctx context.Context, az *authz.Authorizer, actor authz.Actor, p store.Project) bool {
	if p.Visibility == authz.VisPrivate { // quien llegó hasta aquí ya pasó la puerta
		return false
	}
	res := authz.ProjectRes(p)
	res.Visibility = authz.VisPrivate
	return !az.Can(ctx, actor, authz.ProjectRead, res)
}

// De dice si el actor del contexto no es miembro del proyecto de jighub. Sin actor (una tarea de fondo) no hay a quién taparle;
// sin poder saberlo, se tapa.
func De(az *authz.Authorizer, q *store.Queries) func(context.Context, uuid.UUID) bool {
	return func(ctx context.Context, project uuid.UUID) bool {
		actor, known := authz.ActorFrom(ctx)
		if !known {
			return false
		}
		// Se pregunta por cada lectura de la página: una vez por petición (db.Once; una escritura la olvida).
		all := rls.Maintenance(ctx, "claves tapadas: el proyecto de lo que se lee") // idioma: no: motivo interno de RLS
		p, err := db.Once(all, "GetProjectByID", project, func() (store.Project, error) { return q.GetProjectByID(all, project) })
		return err != nil || es(ctx, az, actor, p)
	}
}

// DeJig es De para lo que se lee de jig, que va por el nombre del proyecto en jig. Es miembro quien lo es de cualquiera de los
// proyectos que lo registran.
func DeJig(az *authz.Authorizer, q *store.Queries) func(context.Context, string) bool {
	return func(ctx context.Context, jigdProject string) bool {
		actor, known := authz.ActorFrom(ctx)
		if !known {
			return false
		}
		// Se pregunta por cada lectura y por cada clave de caché de la página: una vez por petición (db.Once).
		all := rls.Maintenance(ctx, "claves tapadas: quién registra el proyecto de jig") // idioma: no: motivo interno de RLS
		rows, err := db.OnceList(all, "ListProjectsByJigdName", jigdProject, func() ([]store.Project, error) {
			return q.ListProjectsByJigdName(all, jigdProject)
		})
		if err != nil || len(rows) == 0 {
			return err != nil
		}
		for _, p := range rows {
			if !es(ctx, az, actor, p) {
				return false
			}
		}
		return true
	}
}
