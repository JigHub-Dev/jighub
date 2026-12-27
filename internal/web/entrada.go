package web

// Lo que toda petición pregunta al entrar, leído junto. Son las mismas consultas que hacen después privateDoor, ssoScoped,
// currentUser y project, que las encuentran recordadas: aquí no se decide nada.

import (
	"context"
	"net/http"

	"jighub/internal/auth"
	"jighub/internal/config"
	"jighub/internal/db"
	"jighub/internal/politica"
	"jighub/internal/store"
)

// juntarEntrada lee de una vez la instalación, la sesión y la organización de la dirección de quien llega con sesión.
func (s *Server) juntarEntrada(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if tok := sessionToken(r); tok != "" && !privateOpen(r.URL.Path) && db.Remembering(r.Context()) {
			hash := auth.SessionHash(tok)
			reads := []func(context.Context) error{
				func(ctx context.Context) error { _, _ = politica.PrivateMode(ctx, s.q); return nil },
				func(ctx context.Context) error { _, _, _ = s.ssoSession(ctx, hash); return nil },
				func(ctx context.Context) error {
					_, _ = s.q.GetSessionUser(ctx, store.GetSessionUserParams{TokenHash: hash})
					return nil
				},
			}
			// En la nube la organización se lee ya ceñido a ella (scope), que aún no ha corrido.
			if slug := orgSlugOfPath(r.URL.Path); slug != "" && s.cfg.Mode != config.ModeCloud {
				reads = append(reads, func(ctx context.Context) error { _, _ = s.q.GetOrgBySlug(ctx, slug); return nil })
			}
			_ = db.Juntas(r.Context(), reads...)
		}
		next.ServeHTTP(w, r)
	})
}

// juntarProyecto lee a la vez el proyecto de la dirección y lo que preguntan las políticas que la organización tenga puestas
// (strongAuthWall y sus dos hermanas), que project pregunta una detrás de otra.
func (s *Server) juntarProyecto(r *http.Request, org store.Organization, u *store.User) {
	if u == nil || !db.Remembering(r.Context()) {
		return
	}
	actor := actorOf(u)
	reads := []func(context.Context) error{func(ctx context.Context) error {
		_, _ = s.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: r.PathValue("proj")})
		return nil
	}}
	if org.RequireSso {
		reads = append(reads, func(ctx context.Context) error { _, _ = s.authz.SSOBlocked(ctx, actor, org.ID); return nil })
	}
	if org.SessionMaxHours != 0 {
		reads = append(reads, func(ctx context.Context) error { _, _ = s.authz.SessionTooOld(ctx, actor, org.ID); return nil })
	}
	if org.RequireStrongAuth {
		reads = append(reads, func(ctx context.Context) error { _, _ = s.authz.StrongAuthBlocked(ctx, actor, org.ID); return nil })
	}
	_ = db.Juntas(r.Context(), reads...)
}
