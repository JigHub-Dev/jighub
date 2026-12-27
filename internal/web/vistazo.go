package web

// El vistazo del enjambre (internal/vistazo): lo atascado y lo que espera a una persona, arriba de la pantalla Enjambre.

import (
	"context"
	"time"

	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/vistazo"
	"jighub/internal/web/vistas/vbase"
)

// swarmVistaSources son de dónde salen el vistazo y el parte.
func (s *Server) swarmVistaSources() vistazo.Sources {
	return vistazo.Sources{Q: s.q, Authz: s.authz, JD: s.jd, Issues: s.issues, Deployments: s.deploys, Tasks: s.TaskRuns(), Limits: s.agentLimits, Budgets: s.budgets}
}

// swarmVista reúne el vistazo para u, miembro del proyecto. Se guarda unos segundos por persona, porque la pantalla se
// sondea; con un token en la petición no se guarda (su alcance puede ser más corto que el de la cuenta).
func (s *Server) swarmVista(ctx context.Context, ref vbase.ProjectRef, u *store.User, folders []jigd.Folder) vistazo.View {
	actor, token := ctxActor(ctx)
	if !token {
		actor = actorOf(u)
	}
	load := func() (vistazo.View, error) {
		return s.swarmVistaSources().Load(ctx, actor, ref.Project, convProject(ref), ref.Base(), folders), nil
	}
	if token || u == nil {
		v, _ := load()
		return v
	}
	v, _ := memo(s.cache, "vistazo:"+s.llave(ctx, ref.Project)+":"+u.ID.String()+":"+string(idioma.Actual(ctx)), 3*time.Second, load)
	return v
}
