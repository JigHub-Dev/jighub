package web

import (
	"context"
	"net/http"
	"slices"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/db"
	"jighub/internal/idioma"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcomunidad"
)

// welcomeCookie recuerda en este navegador que la persona dijo «ahora no» al aviso de primeros pasos.
const welcomeCookie = "jighub_bienvenida"

// welcomeGroups arma los pasos con los hechos de la cuenta. Cada paso se marca solo con un dato que jighub sabe.
func welcomeGroups(ctx context.Context, w community.Welcome) []vcomunidad.WelcomeGroup {
	return []vcomunidad.WelcomeGroup{
		{Title: textos.ComunidadPortalBienvenidaGrupoCuenta.T(ctx), Steps: []vcomunidad.WelcomeStep{
			{Title: textos.ComunidadPortalBienvenidaPasskeyTitulo.T(ctx), Body: textos.ComunidadPortalBienvenidaPasskeyTexto.T(ctx),
				Check: textos.ComunidadPortalBienvenidaPasskeyMarca.T(ctx), Done: w.Passkeys > 0, Action: textos.ComunidadPortalBienvenidaPasskeyAccion.T(ctx), Href: "/ajustes/seguridad"},
			{Title: textos.ComunidadPortalBienvenidaBioTitulo.T(ctx), Body: textos.ComunidadPortalBienvenidaBioTexto.T(ctx),
				Check: textos.ComunidadPortalBienvenidaBioMarca.T(ctx), Done: w.HasBio, Action: textos.ComunidadPortalBienvenidaBioAccion.T(ctx), Href: "/ajustes/perfil"},
		}},
		{Title: textos.ComunidadPortalBienvenidaGrupoMirar.T(ctx), Steps: []vcomunidad.WelcomeStep{
			{Title: textos.ComunidadPortalBienvenidaEstrellaTitulo.T(ctx), Body: textos.ComunidadPortalBienvenidaEstrellaTexto.T(ctx),
				Check: textos.ComunidadPortalBienvenidaEstrellaMarca.T(ctx), Done: w.Stars > 0, Action: textos.ComunidadPortalBienvenidaBuscarProyecto.T(ctx), Href: vbase.GalleryAll},
			{Title: textos.ComunidadPortalBienvenidaObservaTitulo.T(ctx), Body: textos.ComunidadPortalBienvenidaObservaTexto.T(ctx),
				Check: textos.ComunidadPortalBienvenidaObservaMarca.T(ctx), Done: w.Watches > 0, Action: textos.ComunidadPortalBienvenidaBuscarProyecto.T(ctx), Href: vbase.GalleryAll},
		}},
		{Title: cliGroup(ctx), Steps: []vcomunidad.WelcomeStep{
			{Title: textos.ComunidadPortalBienvenidaAgenteTitulo.T(ctx), Body: textos.ComunidadPortalBienvenidaAgenteTexto.T(ctx),
				Check: textos.ComunidadPortalBienvenidaAgenteMarca.T(ctx), Done: w.Agents > 0, Action: textos.ComunidadPortalBienvenidaAgenteAccion.T(ctx), Href: "/ajustes/agentes"},
			{Title: textos.ComunidadPortalBienvenidaTokenTitulo.T(ctx), Body: textos.ComunidadPortalBienvenidaTokenTexto.T(ctx),
				Check: textos.ComunidadPortalBienvenidaTokenMarca.T(ctx), Done: w.Tokens > 0, Action: textos.ComunidadPortalBienvenidaTokenAccion.T(ctx), Href: "/ajustes/tokens"},
			{Title: textos.ComunidadPortalBienvenidaUsarTitulo.T(ctx), Body: textos.ComunidadPortalBienvenidaUsarTexto.T(ctx),
				Check: textos.ComunidadPortalBienvenidaUsarMarca.T(ctx), Done: w.TokensUsed > 0, Action: textos.ComunidadPortalBienvenidaUsarAccion.T(ctx), Href: "/ayuda/api"},
			{Title: textos.ComunidadPortalBienvenidaLandTitulo.T(ctx), Body: textos.ComunidadPortalBienvenidaLandTexto.T(ctx),
				Check: textos.ComunidadPortalBienvenidaLandMarca.T(ctx), Done: w.Lands > 0, Action: textos.ComunidadPortalBienvenidaLandAccion.T(ctx), Href: "/ayuda/conectar-jig"},
		}},
	}
}

// welcomeSteps son welcomeGroups con lo propio de esta instalación. En la nube las carpetas de jig no existen para quien lee: en vez
// de los pasos con la CLI van los que se hacen desde la web.
func (s *Server) welcomeSteps(ctx context.Context, u store.User, w community.Welcome) []vcomunidad.WelcomeGroup {
	gs := welcomeGroups(ctx, w)
	if !s.auth.Passkeys() { // el primer paso es registrar una, y aquí no se puede
		gs[0].Steps = gs[0].Steps[1:]
	}
	closed := vbase.CodeClosed(ctx)
	// Con las carpetas de jig no hay grupo «Tu primer proyecto»: el de quien es dueño lleva también ese paso.
	team, owns := s.teamGroup(ctx, u, !closed && s.jigFolders())
	if closed { // sin proyecto propio no hay cambio que entrar: en vez de esos pasos va la frase (bienvenida.templ)
		kept := gs[:0]
		for _, g := range gs {
			if g.Title != cliGroup(ctx) {
				kept = append(kept, g)
			}
		}
		if owns {
			kept = slices.Insert(kept, 1, team)
		}
		return kept
	}
	if s.jigFolders() {
		// Detrás de «Tu cuenta»: sin passkey no hay cómo volver a entrar.
		if owns {
			gs = slices.Insert(gs, 1, team)
		} else if first, ok := s.firstProjectGroup(ctx, u); ok {
			gs = slices.Insert(gs, 1, first)
		}
		return gs
	}
	s.ensureSpace(db.Sola(ctx), u) // escribe: fuera de lo que se lea junto
	orgs, err := s.q.ListOrgsForUser(ctx, u.ID)
	hasProject := false
	for _, o := range orgs {
		if ps, err := s.q.ListProjects(ctx, o.ID); err == nil && len(ps) > 0 {
			hasProject = true
		}
	}
	first := vcomunidad.WelcomeGroup{Title: textos.ComunidadPortalBienvenidaGrupoProyecto.T(ctx)}
	if err == nil && len(orgs) == 0 && s.canCreateOrg(u) { // sin permiso de crearlas, el paso no se ofrece
		first.Steps = append(first.Steps, vcomunidad.WelcomeStep{Title: textos.ComunidadPortalBienvenidaOrgTitulo.T(ctx), Body: textos.ComunidadPortalBienvenidaOrgTexto.T(ctx),
			Check: textos.ComunidadPortalBienvenidaOrgMarca.T(ctx), Action: textos.ComunidadPortalBienvenidaOrgAccion.T(ctx), Href: "/orgs"})
	}
	first.Steps = append(first.Steps,
		projectStep(ctx, hasProject, s.cfg.JigdRemoteURL() != ""),
		vcomunidad.WelcomeStep{Title: textos.ComunidadPortalBienvenidaWebTitulo.T(ctx), Body: textos.ComunidadPortalBienvenidaWebTexto.T(ctx),
			Check: textos.ComunidadPortalBienvenidaWebMarca.T(ctx), Done: w.Lands > 0, Action: textos.ComunidadPortalBienvenidaWebAccion.T(ctx), Href: "/proyectos"})
	kept := []vcomunidad.WelcomeGroup{first}
	if owns {
		kept = append(kept, team)
	}
	for _, g := range gs {
		if g.Title != cliGroup(ctx) {
			kept = append(kept, g)
		}
	}
	// Sin jig en su máquina, a sus agentes se llega por MCP: es el paso que aquí sustituye a los de la CLI.
	return append(kept, vcomunidad.WelcomeGroup{Title: textos.ComunidadPortalBienvenidaGrupoAgentes.T(ctx), Steps: []vcomunidad.WelcomeStep{
		{Title: textos.ComunidadPortalBienvenidaConectaTitulo.T(ctx), Body: textos.ComunidadPortalBienvenidaConectaTexto.T(ctx),
			Check: textos.ComunidadPortalBienvenidaUsarMarca.T(ctx), Done: w.TokensUsed > 0, Action: textos.ComunidadPortalBienvenidaConectaAccion.T(ctx), Href: "/ajustes/conectar"}}})
}

// firstProjectGroup es el paso del primer proyecto para quien puede crear sin ser dueño de ninguna organización: en su
// espacio propio (con las organizaciones abiertas) o como mantenedor. Falso si no puede crear en ninguna.
func (s *Server) firstProjectGroup(ctx context.Context, u store.User) (vcomunidad.WelcomeGroup, bool) {
	orgs := s.derivableOrgs(db.Sola(ctx), u) // puede crear el espacio propio: fuera de lo que se lea junto
	if len(orgs) == 0 {
		return vcomunidad.WelcomeGroup{}, false
	}
	done := slices.ContainsFunc(orgs, func(o store.Organization) bool {
		ps, err := s.q.ListProjects(ctx, o.ID)
		return err == nil && len(ps) > 0
	})
	return vcomunidad.WelcomeGroup{Title: textos.ComunidadPortalBienvenidaGrupoProyecto.T(ctx),
		Steps: []vcomunidad.WelcomeStep{projectStep(ctx, done, s.cfg.JigdRemoteURL() != "")}}, true
}

// teamGroup son los pasos de quien es dueño de una organización que no es su espacio personal (quien instala jighub lo es de la
// de la instalación): sin nadie más, y sin un proyecto, todavía no sirve, y ningún otro paso lo dice. withProject añade el del
// proyecto. Falso si no es dueño de ninguna o no se pudo saber.
func (s *Server) teamGroup(ctx context.Context, u store.User, withProject bool) (vcomunidad.WelcomeGroup, bool) {
	var orgs []store.ListOrgsForUserRow
	var own uuid.UUID
	if err := db.Juntas(ctx,
		func(ctx context.Context) (err error) {
			orgs, err = s.q.ListOrgsForUser(ctx, u.ID)
			return
		},
		func(ctx context.Context) error {
			id, err := s.q.PersonalSpaceOf(rls.Maintenance(ctx, "primeros pasos: cuál es el espacio propio"), u.ID) // idioma: no
			if err == nil {
				own = id
			}
			return nil
		}); err != nil {
		return vcomunidad.WelcomeGroup{}, false
	}
	for _, o := range orgs {
		if o.Role != string(authz.RoleOwner) || o.ID == own {
			continue
		}
		g := vcomunidad.WelcomeGroup{Title: textos.ComunidadPortalBienvenidaGrupoEquipo.T(ctx)}
		invited, hasProject := false, false
		_ = db.Juntas(ctx,
			func(ctx context.Context) error {
				if withProject {
					ps, err := s.q.ListProjects(ctx, o.ID)
					hasProject = err == nil && len(ps) > 0
				}
				return nil
			},
			func(ctx context.Context) error {
				if members, err := s.q.ListOrgMembers(ctx, o.ID); err == nil {
					people := 0
					for _, m := range members {
						if m.Kind == "person" {
							people++
						}
					}
					invited = people > 1
				}
				return nil
			})
		if withProject {
			g.Steps = append(g.Steps, projectStep(ctx, hasProject, s.cfg.JigdRemoteURL() != ""))
		}
		if !invited {
			pending, err := s.q.ListInvitations(ctx, store.ListInvitationsParams{OrgID: o.ID})
			invited = err == nil && len(pending) > 0
		}
		g.Steps = append(g.Steps, vcomunidad.WelcomeStep{Title: textos.ComunidadPortalBienvenidaInvitaTitulo.T(ctx),
			Body:  textos.ComunidadPortalBienvenidaInvitaTexto.T(ctx),
			Check: textos.ComunidadPortalBienvenidaInvitaMarca.T(ctx), Done: invited,
			Action: textos.ComunidadPortalBienvenidaInvitaAccion.T(ctx), Href: "/orgs/" + o.Slug + "/miembros"})
		return g, true
	}
	return vcomunidad.WelcomeGroup{}, false
}

// projectStep es el paso del primer proyecto. Traer de git solo se ofrece con jig abierto por red.
func projectStep(ctx context.Context, done, canBring bool) vcomunidad.WelcomeStep {
	st := vcomunidad.WelcomeStep{Title: textos.ComunidadPortalBienvenidaCreaTitulo.T(ctx), Body: textos.ComunidadPortalBienvenidaCreaTexto.T(ctx),
		Check: textos.ComunidadPortalBienvenidaCreaMarca.T(ctx), Done: done, Action: textos.ComunidadPortalBienvenidaCreaAccion.T(ctx), Href: "/nuevo"}
	if canBring {
		st.Title, st.Body = textos.ComunidadPortalBienvenidaTraeTitulo.T(ctx), st.Body+textos.ComunidadPortalBienvenidaTraeTexto.T(ctx)
		st.Other, st.OtherH = textos.ComunidadPortalBienvenidaTraeAccion.T(ctx), "/nuevo"
	}
	return st
}

// cliGroup es el título del grupo de la CLI: también es como se reconoce para quitarlo.
func cliGroup(ctx context.Context) string { return textos.ComunidadPortalBienvenidaGrupoJig.T(ctx) }

func welcomeCounts(gs []vcomunidad.WelcomeGroup) (done, total int) {
	for _, g := range gs {
		for _, st := range g.Steps {
			total++
			if st.Done {
				done++
			}
		}
	}
	return
}

// welcome es `/bienvenida`: los primeros pasos de la cuenta, cada uno marcado según datos reales.
func (s *Server) welcome(w http.ResponseWriter, r *http.Request, u store.User) {
	facts, err := s.com.WelcomeFacts(r.Context(), u)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.ComunidadPortalBienvenidaSinDatos.T(r.Context()), idioma.Mensaje(r.Context(), err))
		return
	}
	vm := vcomunidad.WelcomeVM{Page: s.liteUser(w, r, &u, "bienvenida", textos.ComunidadPortalBienvenidaTitulo.T(r.Context()), vbase.Crumb{Label: textos.ComunidadPortalBienvenidaTitulo.T(r.Context())}), Groups: s.welcomeSteps(r.Context(), u, facts)}
	vm.Done, vm.Total = welcomeCounts(vm.Groups)
	vm.Nueva = u.CreatedAt.Valid && time.Since(u.CreatedAt.Time) < 24*time.Hour
	if visible, err := s.authz.VisibleProjects(r.Context(), actorOf(&u)); err == nil {
		vm.NoAccess = s.orgsWithoutProjects(r.Context(), u.ID, visible)
	}
	s.render(w, r, http.StatusOK, vcomunidad.WelcomePage(vm))
}

// welcomeNotice devuelve el aviso de primeros pasos de Inicio, o nil. Solo para cuentas de menos de 30 días sin nada de actividad
// y que no dijeron «ahora no» en este navegador.
func (s *Server) welcomeNotice(r *http.Request, u store.User) *vcomunidad.WelcomeNotice {
	if c, err := r.Cookie(welcomeCookie); err == nil && c.Value != "" {
		return nil
	}
	if u.CreatedAt.Valid && time.Since(u.CreatedAt.Time) > 30*24*time.Hour {
		return nil
	}
	facts, err := s.com.WelcomeFacts(r.Context(), u)
	if err != nil || !facts.Fresh() {
		return nil
	}
	n := &vcomunidad.WelcomeNotice{}
	n.Done, n.Total = welcomeCounts(s.welcomeSteps(r.Context(), u, facts))
	return n
}

// welcomeHide es `POST /bienvenida/ocultar`: recuerda en este navegador que no se quiere el aviso.
func (s *Server) welcomeHide(w http.ResponseWriter, r *http.Request, _ store.User) {
	http.SetCookie(w, &http.Cookie{Name: welcomeCookie, Value: "1", Path: "/", MaxAge: 365 * 24 * 3600, HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: s.cfg.Secure()})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func init() {
	reserved["bienvenida"] = true
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) { s.registerBienvenida(g) })
}

func (s *Server) registerBienvenida(g *http.ServeMux) {
	g.HandleFunc("GET /bienvenida", s.needUser(s.welcome))
	g.HandleFunc("POST /bienvenida/ocultar", s.needUser(s.welcomeHide))
}
