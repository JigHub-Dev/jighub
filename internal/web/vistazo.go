package web

// El vistazo del enjambre (internal/vistazo): lo atascado y lo que espera a una persona, arriba de la pantalla Enjambre.

import (
	"context"
	"strconv"
	"time"

	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/vistazo"
)

// swarmVistaSources son de dónde salen el vistazo y el parte.
func (s *Server) swarmVistaSources() vistazo.Sources {
	return vistazo.Sources{Q: s.q, Authz: s.authz, JD: s.jd, Issues: s.issues, Deployments: s.deploys, Tasks: s.TaskRuns(), Limits: s.agentLimits, Budgets: s.budgets}
}

// swarmVista reúne el vistazo para u, miembro del proyecto. Se guarda unos segundos por persona, porque la pantalla se
// sondea; con un token en la petición no se guarda (su alcance puede ser más corto que el de la cuenta).
func (s *Server) swarmVista(ctx context.Context, ref ProjectRef, u *store.User, folders []jigd.Folder) vistazo.View {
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
	v, _ := memo(s.cache, "vistazo:"+jigKey(ref.Project)+":"+u.ID.String(), 3*time.Second, load)
	return v
}

// vistaTitle es el título de un panel con cuántas cosas lleva.
func vistaTitle(title string, n int) string { return title + " (" + strconv.Itoa(n) + ")" }

// vistaPill dice el color y el icono de la marca de cada clase; el texto de la marca es el que dice la clase.
func vistaPill(k vistazo.Kind) (kind, icon string) {
	switch k {
	case vistazo.Question:
		return "accion", "message-square"
	case vistazo.Approval:
		return "accion", "shield-check"
	case vistazo.HeldChange:
		return "accion", "undo-2"
	case vistazo.Deployment:
		return "accion", "globe"
	case vistazo.Task:
		return "accion", "clipboard-check"
	case vistazo.Limit:
		return "accion", "circle-pause"
	case vistazo.Budget:
		return "accion", "circle-pause"
	case vistazo.Red:
		return "peligro", "triangle-alert"
	case vistazo.Conflict:
		return "aviso", "git-merge"
	case vistazo.CheckFailed:
		return "peligro", "circle-x"
	case vistazo.Refused:
		return "aviso", "ban"
	case vistazo.Blocked:
		return "aviso", "octagon-alert"
	case vistazo.Cut:
		return "aviso", "triangle-alert"
	case vistazo.Alert:
		return "aviso", "triangle-alert"
	case vistazo.SaysStuck:
		return "aviso", "octagon-alert"
	case vistazo.NoSignal:
		return "neutro", "circle-dashed"
	}
	return "aviso", "clock"
}
