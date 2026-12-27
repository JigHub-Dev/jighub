package web

// Lo que toda petición pregunta al entrar, al resolver su proyecto y al pintar la cabecera, leído junto. Son las mismas
// consultas que hacen después privateDoor, ssoScoped, currentUser, project y render, que las encuentran recordadas: aquí no
// se decide nada.

import (
	"context"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/congelacion"
	"jighub/internal/db"
	"jighub/internal/politica"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

// juntarEntrada lee de una vez la instalación, la sesión y la organización de la dirección de quien llega con sesión; de quien
// llega a la API con ficha, la instalación y la organización.
func (s *Server) juntarEntrada(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if rest, ok := strings.CutPrefix(r.URL.Path, "/api/v1/projects/"); ok && r.Header.Get("Authorization") != "" && s.cfg.Mode != config.ModeCloud && db.Remembering(r.Context()) {
			slug, _, _ := strings.Cut(rest, "/")
			_ = db.Juntas(r.Context(),
				func(ctx context.Context) error { _, _ = politica.PrivateMode(ctx, s.q); return nil },
				func(ctx context.Context) error { _, _ = s.q.GetOrgBySlug(ctx, slug); return nil })
		}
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
		// Quien llega sin cuenta a una página: la puerta privada pregunta por la instalación y la ruta, por la organización.
		if slug := orgSlugOfPath(r.URL.Path); slug != "" && sessionToken(r) == "" && paginaEntera(r) && s.cfg.Mode != config.ModeCloud && db.Remembering(r.Context()) {
			_ = db.Juntas(r.Context(),
				func(ctx context.Context) error { _, _ = politica.PrivateMode(ctx, s.q); return nil },
				func(ctx context.Context) error { _, _ = s.q.GetOrgBySlug(ctx, slug); return nil })
		}
		next.ServeHTTP(w, r)
	})
}

// paginaEntera dice si se pide una página con cabecera: la que abre el navegador o un enlace seguido con hx-boost. Solo
// decide qué se lee por adelantado.
func paginaEntera(r *http.Request) bool {
	if r.Method != http.MethodGet {
		return false
	}
	if r.Header.Get("HX-Request") != "" {
		return r.Header.Get("HX-Boosted") != ""
	}
	return strings.Contains(r.Header.Get("Accept"), "text/html")
}

// juntarProyecto lee de una vez lo que project y la cabecera preguntan después: el proyecto de la dirección, las políticas
// que la organización tenga puestas, los permisos, lo que la página dice del proyecto y lo de la persona. No decide nada:
// cada cosa queda recordada y se vuelve a pedir donde se usa (a la base otra vez si entre tanto se escribió).
func (s *Server) juntarProyecto(r *http.Request, org store.Organization, u *store.User) {
	if !db.Remembering(r.Context()) {
		return
	}
	if u == nil {
		s.juntarVisita(r, org)
		return
	}
	actor := actorOf(u)
	reads := []func(context.Context) error{func(ctx context.Context) error {
		p, err := s.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: r.PathValue("proj")})
		if err == nil {
			_ = db.Juntas(ctx, s.lecturasDelProyecto(r, vbase.ProjectRef{Org: org, Project: p}, u)...)
		}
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
	if paginaEntera(r) {
		reads = append(reads, s.lecturasDeCabecera(r, *u)...)
	}
	_ = db.Juntas(r.Context(), reads...)
}

// juntarVisita es lo mismo para quien llega sin cuenta a una página de un proyecto público: su anuncio y lo de la cabecera.
// De uno que no es público no se lee nada más: responde como lo que no existe.
func (s *Server) juntarVisita(r *http.Request, org store.Organization) {
	if !paginaEntera(r) {
		return
	}
	p, err := s.q.GetProject(r.Context(), store.GetProjectParams{OrgID: org.ID, Slug: r.PathValue("proj")})
	if err != nil || p.Visibility != authz.VisPublic {
		return
	}
	_ = db.Juntas(r.Context(), append(s.lecturasDelMarco(vbase.ProjectRef{Org: org, Project: p}),
		func(ctx context.Context) error { _, _, _ = s.com.ProjectNotice(ctx, p.ID); return nil },
		func(ctx context.Context) error {
			if s.jd != nil {
				s.jd.Vista(ctx, p.JigdProject)
			}
			return nil
		})...)
}

// lecturasDelProyecto son lo que se pregunta del proyecto ref para quien llega con sesión.
func (s *Server) lecturasDelProyecto(r *http.Request, ref vbase.ProjectRef, u *store.User) []func(context.Context) error {
	p := ref.Project
	reads := []func(context.Context) error{
		func(ctx context.Context) error {
			s.authz.AdelantarSobre(ctx, actorOf(u), authz.ProjectRes(p))
			return nil
		},
		func(ctx context.Context) error { _, _ = s.com.BlockedInProject(ctx, p.ID, *u); return nil },
		func(ctx context.Context) error { _, _, _ = s.com.ProjectNotice(ctx, p.ID); return nil },
	}
	if p.Visibility != authz.VisPrivate && s.jd != nil { // de lo que no es privado se mira si quien lee es miembro (llave)
		reads = append(reads, func(ctx context.Context) error { s.jd.Vista(ctx, p.JigdProject); return nil })
	}
	if u.Kind != "agent" { // solo se enseña a quien modera (withProjectModBadge), que es quien decide
		reads = append(reads, func(ctx context.Context) error { _, _ = s.q.CountOpenModerationOfProject(ctx, &p.ID); return nil })
	}
	if paginaEntera(r) {
		reads = append(reads, s.lecturasDelMarco(ref)...)
	}
	return reads
}

// lecturasDelMarco son lo que la cabecera de un proyecto lee al pintarse: las cifras de las pestañas y la congelación.
func (s *Server) lecturasDelMarco(ref vbase.ProjectRef) []func(context.Context) error {
	id := ref.Project.ID
	reads := []func(context.Context) error{
		func(ctx context.Context) error { _, _ = s.q.CountIssues(ctx, id); return nil },
		func(ctx context.Context) error { _, _ = s.q.CountProposals(ctx, id); return nil },
	}
	if s.freeze != nil {
		reads = append(reads, func(ctx context.Context) error { _, _ = s.ventanas(ctx, id); return nil })
	}
	return reads
}

// ventanas son las de congelación del proyecto, leídas una vez por petición.
func (s *Server) ventanas(ctx context.Context, project uuid.UUID) ([]congelacion.Window, error) {
	return db.OnceList(ctx, "congelacion.List", project, func() ([]congelacion.Window, error) { return s.freeze.List(ctx, project) })
}

// lecturasDeCabecera son lo que la cabecera y sus franjas preguntan de la persona.
func (s *Server) lecturasDeCabecera(r *http.Request, u store.User) []func(context.Context) error {
	return []func(context.Context) error{
		func(ctx context.Context) error { s.contadores(r.WithContext(ctx), u); return nil },
		func(ctx context.Context) error { s.withLoginAlerts(r.WithContext(ctx)); return nil },
		func(ctx context.Context) error { s.withNews(r.WithContext(ctx)); return nil },
		func(ctx context.Context) error {
			if slug := orgSlugOfPath(r.URL.Path); slug != "" {
				_, _ = s.q.GetOrgAnnouncementForMember(ctx, store.GetOrgAnnouncementForMemberParams{UserID: u.ID, Slug: slug})
			}
			return nil
		},
	}
}

// contadores son los números de la cabecera, tal como los deja withBadge en el contexto, y lo que rechazó la red al contarlos.
type contadores struct {
	avisos, reportes any
	anotar           func(context.Context)
}

// contadores los calcula una vez por petición, y otra si entre tanto se escribió. Se pueden pedir antes de saber qué se va a
// responder, así que lo que rechace la red queda aparte hasta que se pinta la cabecera (conCabecera).
func (s *Server) contadores(r *http.Request, u store.User) contadores {
	c, _ := db.Once(r.Context(), "web.contadores", u.ID, func() (contadores, error) {
		aparte, anotar := authz.Aparte(r.Context())
		ctx := s.withBadge(r.WithContext(aparte)).Context()
		return contadores{ctx.Value(vbase.CtxBadge{}), ctx.Value(vbase.CtxModBadge{}), anotar}, nil
	})
	return c
}

// conCabecera deja en la petición los contadores y los accesos nuevos, leídos junto con lo demás que pinta la cabecera. Lo
// que ya se leyó al entrar al proyecto no vuelve a la base.
func (s *Server) conCabecera(r *http.Request) *http.Request {
	u, ok := s.currentUser(r)
	if !ok {
		return r
	}
	if db.Remembering(r.Context()) {
		reads := s.lecturasDeCabecera(r, u)
		if ref, in := r.Context().Value(claveProyecto{}).(vbase.ProjectRef); in && paginaEntera(r) {
			reads = append(reads, s.lecturasDelMarco(ref)...)
		}
		_ = db.Juntas(r.Context(), reads...)
	}
	c := s.contadores(r, u)
	ctx := r.Context()
	c.anotar(ctx)
	if c.avisos != nil {
		ctx = context.WithValue(ctx, vbase.CtxBadge{}, c.avisos)
	}
	if c.reportes != nil {
		ctx = context.WithValue(ctx, vbase.CtxModBadge{}, c.reportes)
	}
	return s.withLoginAlerts(r.WithContext(ctx))
}
