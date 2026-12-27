package web

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/backoff"
	"jighub/internal/jigd"
	"jighub/internal/obs"
	"jighub/internal/politica"
	"jighub/internal/timbre"
)

// jigdVisibility refleja en jig (`project_access`, P11) la visibilidad de un proyecto: público en jighub es público en jig;
// interno y privado son privado en jig. La visibilidad se decide solo en jighub.
type jigdVisibility struct {
	jd     *jigd.Client
	forget func() // olvida las cachés de la web (Server.forgetJig)
}

// JigdSink es con qué escribe en jig una orden suelta del servidor (cmd/jighub): lo mismo que el servidor, sin cachés que
// olvidar.
func JigdSink(jd *jigd.Client) accounts.VisibilitySink { return jigdVisibility{jd: jd} }

func (v jigdVisibility) SetPublic(ctx context.Context, actor, jigdProject string, public bool) error {
	return closedIfMissing(public, v.jd.SetProjectPublic(asActor(ctx, actor), jigdProject, public))
}

// SetAccess es SetPublic diciendo además si el proyecto es público en jighub (accounts.accessSink).
func (v jigdVisibility) SetAccess(ctx context.Context, actor, jigdProject string, public, publicProject bool) error {
	return closedIfMissing(public, v.jd.SetProjectAccess(asActor(ctx, actor), jigdProject, public, publicProject))
}

// asActor hace que jig registre a actor; «» es la identidad de servicio.
func asActor(ctx context.Context, actor string) context.Context {
	if actor == "" {
		return ctx
	}
	return jigd.WithIdentity(ctx, jigd.Identity{Handle: actor})
}

// closedIfMissing: lo que jig ya no tiene está cerrado; un 404 de un proxy no lo dice.
func closedIfMissing(public bool, err error) error {
	if !public && jigd.IsMissing(err) {
		return nil
	}
	return err
}

// Identify es la huella del proyecto que hoy tiene ese nombre (accounts.JigPrint).
func (v jigdVisibility) Identify(ctx context.Context, jigdProject string) (accounts.JigPrint, error) {
	info, err := v.jd.ProjectInfo(ctx, jigdProject)
	if jigd.IsNotFound(err) {
		return accounts.JigPrint{}, nil
	}
	return accounts.JigPrint{ID: info.ProjectID, CreatedMs: info.CreatedUnixMs}, err
}

// ListProjects es la llamada de cada ronda de la comparación (accounts.CompareWithJig).
func (v jigdVisibility) ListProjects(ctx context.Context) ([]string, map[string]string, error) {
	return v.jd.ProjectIDs(ctx)
}

// SetHeld pasa al cliente de jig los nombres en duda (accounts.RefreshHeld); si cambiaron, se olvida lo leído.
func (v jigdVisibility) SetHeld(names []string) {
	if v.jd.SetHeld(names) && v.forget != nil {
		v.forget()
	}
}

// Forget olvida lo leído de jig (accounts.Forget).
func (v jigdVisibility) Forget() {
	if v.forget != nil {
		v.forget()
	}
}

// closeRetry es cada cuánto se reintentan los cierres que jig no confirmó, y se mira si hay alguno mientras no haya timbre que avise;
// con él y sin nada pendiente, solo queda la red de cada closeReview.
const (
	closeRetry  = 3 * time.Second
	closeReview = time.Minute
)

// compareEvery es cada cuánto se compara lo que jig tiene con lo registrado.
const compareEvery = time.Minute

// compareWithJig es el trabajo aparte que compara jig con lo registrado (accounts/comparacion.go).
func (s *Server) compareWithJig(ctx context.Context) {
	for {
		s.CompareJig(authz.AsSystem(ctx))
		s.publishPublic(ctx)
		if !backoff.Sleep(ctx, compareEvery) {
			return
		}
	}
}

// publishPublic dice a jig los proyectos públicos que faltan por decirle (accounts/publico.go).
func (s *Server) publishPublic(ctx context.Context) {
	defer obs.Rescue("web.publicos")
	if s.leader == nil || s.leader() {
		s.accounts.SyncPublicProjects(ctx)
	}
}

// CompareJig es una ronda. Quien no hace el mantenimiento no marca nada: solo anota qué proyectos tiene jig.
func (s *Server) CompareJig(ctx context.Context) {
	defer obs.Rescue("web.comparar_jig") // va en una goroutine aparte: un pánico aquí pierde la ronda, no el proceso
	if s.leader != nil && !s.leader() {
		s.refreshJigNames(ctx)
		return
	}
	names, err := s.accounts.CompareWithJig(ctx)
	if err != nil && ctx.Err() == nil {
		slog.Warn("identidad en jig: comparación incompleta; lo demás queda como en la anterior", "error", err)
	}
	if names != nil {
		s.jigNames.Store(&names)
	}
}

// refreshJigNames anota los proyectos que tiene jig; si no contesta se queda la lista anterior.
func (s *Server) refreshJigNames(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if names, err := s.jd.Projects(ctx); err == nil {
		s.jigNames.Store(&names)
	}
}

// jigProjects son los proyectos de jig según la última comparación buena: con ellos se decide si un token lleva `all:`.
func (s *Server) jigProjects(context.Context) ([]string, error) {
	if names := s.jigNames.Load(); names != nil {
		return *names, nil
	}
	return nil, errors.New("todavía no se sabe qué proyectos tiene jig") // idioma: no
}

// retryCloses reintenta en segundos los cierres pendientes hasta que ctx termina.
func (s *Server) retryCloses(ctx context.Context) {
	failing, pending := false, 0
	round := func() {
		defer obs.Rescue("web.cierres")
		s.accounts.RefreshHeld(ctx) // también quien no hace el mantenimiento: lo pudo decidir otro proceso
		if s.leader != nil && !s.leader() {
			pending = 0
			return
		}
		left, err := s.accounts.RetryPendingCloses(authz.AsSystem(ctx))
		pending = left
		if err != nil && !failing && ctx.Err() == nil {
			slog.Warn("visibilidad: quedan cierres pendientes en jig; se siguen reintentando", "pendientes", left, "error", err)
		}
		failing = err != nil
	}
	heard := s.timbre.Oir(timbre.Cierres, timbre.Dudas)
	for {
		wait, ring := closeReview, heard
		if failing || pending > 0 || !s.timbre.Vivo() { // a su ritmo, avisen o no
			wait, ring = closeRetry, nil
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-ring:
			t.Stop()
		case <-t.C:
		}
		round()
	}
}

// syncVisibility deja jig como dice jighub: recorre los proyectos y corrige los que difieren (por ejemplo tras un fallo entre
// los dos pasos de un cambio, o un proyecto que ya era público en jig antes de registrarse). La lista solo sirve para elegir a
// cuáles mirar: lo que se escribe lo vuelve a leer ApplyVisibility con su turno tomado. Un jigd que no responde se salta.
func (s *Server) syncVisibility(ctx context.Context) {
	ctx = authz.AsSystem(ctx) // la visibilidad ya la decidió en jighub quien podía
	// Primero lo pendiente de cerrar.
	if left, err := s.accounts.RetryPendingCloses(ctx); err != nil {
		slog.Warn("visibilidad: quedan cierres pendientes en jig", "pendientes", left, "error", err)
	}
	projects, err := s.q.ListAllProjects(ctx)
	if err != nil {
		slog.Error("visibilidad: no se pudieron leer los proyectos", "error", err)
		return
	}
	reads, err := politica.PublicReads(ctx, s.q)
	if err != nil {
		slog.Error("visibilidad: no se pudo leer el interruptor de lecturas sin cuenta", "error", err)
		return
	}
	for _, p := range projects {
		if ctx.Err() != nil {
			return
		}
		if accounts.Replaced(p.JigdProject) || p.JigdDoubtMs != nil { // desligada o en duda: no hay nada que abrir
			continue
		}
		// En cuarentena o cerrado al restaurar es privado en jig aunque la fila diga otra cosa (ListJigdProjectVisibility).
		want := reads && p.Visibility == authz.VisPublic && !authz.ProjectRes(p).Closed
		got, said, err := s.jd.ProjectAccess(ctx, p.JigdProject)
		if err != nil {
			slog.Warn("visibilidad: no se pudo leer project_access", "proyecto", p.JigdProject, "error", err)
			if !want { // sin saber cómo está jig, no se da por cerrado
				s.accounts.CheckLater(ctx, p.JigdProject)
			}
			continue
		}
		if got == want {
			s.fixPublicProject(ctx, p.JigdProject, said)
			continue
		}
		now, err := s.accounts.ApplyVisibility(ctx, "", p.JigdProject)
		if err != nil {
			slog.Error("visibilidad: no se pudo corregir project_access", "proyecto", p.JigdProject, "error", err)
			if got && !now { // jig abierto de algo que no es público, y no se deja cerrar
				s.accounts.CloseFailed(ctx, p.JigdProject)
			}
			continue
		}
		if now == got {
			continue
		}
		slog.Warn("visibilidad: jig difería de jighub y se corrigió", "proyecto", p.JigdProject, "jig_público", got, "ahora", now)
		s.audit.Log(ctx, audit.Event{OrgID: &p.OrgID, ActorKind: "system", Action: audit.VisibilitySynced, ResourceKind: "project", ResourceID: p.Slug,
			Detail: map[string]any{"jig_público_antes": got, "jig_público_ahora": now}}) // idioma: no
	}
}

// fixPublicProject corrige `public_project` si jig no dice lo que jighub. No abre nada; un jig que no lo conoce (said nil)
// no se toca.
func (s *Server) fixPublicProject(ctx context.Context, jigdProject string, said *bool) {
	if said == nil {
		return
	}
	want, err := s.accounts.JigPublic(ctx, jigdProject)
	if err != nil || want == *said {
		return
	}
	if _, err := s.accounts.ApplyVisibility(ctx, "", jigdProject); err != nil {
		slog.Warn("visibilidad: jig no supo si el proyecto es público", "proyecto", jigdProject, "error", err)
	}
}
