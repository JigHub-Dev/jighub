package web

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// welcomeCookie recuerda en este navegador que la persona dijo «ahora no» al aviso de primeros pasos.
const welcomeCookie = "jighub_bienvenida"

// WelcomeStep es un primer paso de una cuenta: se marca hecho con un dato real de la cuenta, y dice cómo se comprobó.
type WelcomeStep struct {
	Title  string
	Body   string
	Check  string // qué dato lo marca como hecho
	Done   bool
	Action string // texto del enlace mientras no está hecho
	Href   string
	Other  string // segunda salida, opcional
	OtherH string
}

// WelcomeGroup es un grupo de pasos con su título.
type WelcomeGroup struct {
	Title string
	Steps []WelcomeStep
}

// WelcomeVM es el dato de la página de bienvenida.
type WelcomeVM struct {
	Page
	Groups []WelcomeGroup
	Done   int
	Total  int
	// NoAccess: organizaciones de las que no ve ningún proyecto (quien llega por un enlace de invitación).
	NoAccess []string
	// Nueva: la cuenta se acaba de crear (el último día): la recibe la ardilla.
	Nueva bool
}

// WelcomeNotice es el aviso de primeros pasos de Para mirar, para una cuenta nueva y sin actividad.
type WelcomeNotice struct {
	Total int
	Done  int
}

// welcomeGroups arma los pasos con los hechos de la cuenta. Cada paso se marca solo con un dato que jighub sabe.
func welcomeGroups(w community.Welcome) []WelcomeGroup {
	return []WelcomeGroup{
		{Title: "Tu cuenta", Steps: []WelcomeStep{
			{Title: "Registra una passkey", Body: "Es tu llave de entrada: Touch ID, una llave de seguridad o el administrador de contraseñas del navegador. Sin ella hay que entrar por otra vía, como un enlace de recuperación.",
				Check: "Se marca cuando tu cuenta tiene al menos una passkey.", Done: w.Passkeys > 0, Action: "Añadir una passkey", Href: "/ajustes/seguridad"},
			{Title: "Cuenta quién eres", Body: "Una línea sobre ti o sobre lo que haces. La ven quienes miran tu perfil público, que puedes ocultar.",
				Check: "Se marca cuando tu perfil tiene una descripción.", Done: w.HasBio, Action: "Editar el perfil", Href: "/ajustes/perfil"},
		}},
		{Title: "Mirar proyectos", Steps: []WelcomeStep{
			{Title: "Destaca un proyecto", Body: "Una estrella lo guarda en tu perfil y lo sube un poco cuando los proyectos se ordenan por estrellas. No avisa a nadie.",
				Check: "Se marca cuando destacaste al menos un proyecto.", Done: w.Stars > 0, Action: "Buscar un proyecto", Href: "/"},
			{Title: "Observa un proyecto", Body: "Observar te suscribe a sus avisos: solo lo importante, todo o nada. Lo que te avise aparece en Para mirar, tu inicio.",
				Check: "Se marca cuando observas al menos un proyecto con avisos.", Done: w.Watches > 0, Action: "Buscar un proyecto", Href: "/"},
		}},
		{Title: cliGroup, Steps: []WelcomeStep{
			{Title: "Crea un agente", Body: "Un agente es una cuenta propia que siempre cuelga de ti: tú respondes por él. Con ella entra cambios con su nombre.",
				Check: "Se marca cuando tienes un agente activo.", Done: w.Agents > 0, Action: "Crear un agente", Href: "/ajustes/agentes"},
			{Title: "Crea un token", Body: "Un token deja a un programa actuar con tu cuenta o con la de un agente, con el alcance que elijas y un vencimiento. Se muestra una sola vez.",
				Check: "Se marca cuando hay un token vigente, tuyo o de un agente tuyo.", Done: w.Tokens > 0, Action: "Crear un token", Href: "/ajustes/tokens"},
			{Title: "Usa el token", Body: "Prueba el token con la API: una petición a /api/v1/user devuelve la cuenta a la que pertenece.",
				Check: "Se marca cuando algún token tuyo o de un agente tuyo ya se usó.", Done: w.TokensUsed > 0, Action: "Cómo usar la API", Href: "/ayuda/api"},
			{Title: "Entra tu primer cambio", Body: "Con la CLI de jig: jig start, edita y jig land «por qué». El cambio aparece en el tronco del proyecto con su motivo.",
				Check: "Se marca cuando hay un cambio en algún tronco con tu nombre o el de un agente tuyo.", Done: w.Lands > 0, Action: "Conectar jig", Href: "/ayuda/conectar-jig"},
		}},
	}
}

// welcomeSteps son welcomeGroups con lo propio de esta instalación. En la nube las carpetas de jig no existen para quien lee: en vez
// de los pasos con la CLI van los que se hacen desde la web.
func (s *Server) welcomeSteps(ctx context.Context, u store.User, w community.Welcome) []WelcomeGroup {
	gs := welcomeGroups(w)
	closed := codeClosed(ctx)
	// Con las carpetas de jig no hay grupo «Tu primer proyecto»: el de quien es dueño lleva también ese paso.
	team, owns := s.teamGroup(ctx, u, !closed && s.jigFolders())
	if closed { // sin proyecto propio no hay cambio que entrar: en vez de esos pasos va la frase (bienvenida.templ)
		kept := gs[:0]
		for _, g := range gs {
			if g.Title != cliGroup {
				kept = append(kept, g)
			}
		}
		if owns {
			kept = slices.Insert(kept, 1, team)
		}
		return kept
	}
	if s.jigFolders() {
		if owns {
			gs = slices.Insert(gs, 1, team) // detrás de «Tu cuenta»: sin passkey no hay cómo volver a entrar
		}
		return gs
	}
	s.ensureSpace(ctx, u)
	orgs, err := s.q.ListOrgsForUser(ctx, u.ID)
	hasProject := false
	for _, o := range orgs {
		if ps, err := s.q.ListProjects(ctx, o.ID); err == nil && len(ps) > 0 {
			hasProject = true
		}
	}
	first := WelcomeGroup{Title: "Tu primer proyecto"}
	if err == nil && len(orgs) == 0 { // una cuenta nueva ya trae su espacio personal
		first.Steps = append(first.Steps, WelcomeStep{Title: "Crea tu organización", Body: "Los proyectos viven dentro de una organización. La tuya empieza en el plan Gratis y ahí ves sus límites.",
			Check: "Se marca cuando perteneces a una organización.", Action: "Crear una organización", Href: "/orgs"})
	}
	first.Steps = append(first.Steps,
		projectStep(hasProject, s.cfg.JigdRemoteURL() != ""),
		WelcomeStep{Title: "Haz tu primer cambio desde la web", Body: "Abre un archivo de tu proyecto y pulsa Editar, o usa Crear archivo. Al guardar, el cambio entra con el motivo que escribas. En cada proyecto también hay issues y discusiones.",
			Check: "Se marca cuando hay un cambio en algún proyecto con tu nombre.", Done: w.Lands > 0, Action: "Ver tus proyectos", Href: "/proyectos"})
	kept := []WelcomeGroup{first}
	if owns {
		kept = append(kept, team)
	}
	for _, g := range gs {
		if g.Title != cliGroup {
			kept = append(kept, g)
		}
	}
	// Sin jig en su máquina, a sus agentes se llega por MCP: es el paso que aquí sustituye a los de la CLI.
	return append(kept, WelcomeGroup{Title: "Tus agentes", Steps: []WelcomeStep{
		{Title: "Conecta un agente", Body: "Por MCP tu agente lee tus proyectos, coge issues y cambia el código con tu permiso y en tu nombre o en el suyo.",
			Check: "Se marca cuando algún token tuyo o de un agente tuyo ya se usó.", Done: w.TokensUsed > 0, Action: "Conectar un agente", Href: "/ajustes/conectar"}}})
}

// teamGroup son los pasos de quien es dueño de una organización que no es su espacio personal (quien instala jighub lo es de la
// de la instalación): sin nadie más, y sin un proyecto, todavía no sirve, y ningún otro paso lo dice. withProject añade el del
// proyecto. Falso si no es dueño de ninguna o no se pudo saber.
func (s *Server) teamGroup(ctx context.Context, u store.User, withProject bool) (WelcomeGroup, bool) {
	orgs, err := s.q.ListOrgsForUser(ctx, u.ID)
	if err != nil {
		return WelcomeGroup{}, false
	}
	own, err := s.q.PersonalSpaceOf(rls.Maintenance(ctx, "primeros pasos: cuál es el espacio propio"), u.ID)
	if err != nil {
		own = uuid.Nil
	}
	for _, o := range orgs {
		if o.Role != string(authz.RoleOwner) || o.ID == own {
			continue
		}
		g := WelcomeGroup{Title: "Tu equipo"}
		if withProject {
			ps, err := s.q.ListProjects(ctx, o.ID)
			g.Steps = append(g.Steps, projectStep(err == nil && len(ps) > 0, s.cfg.JigdRemoteURL() != ""))
		}
		invited := false
		if members, err := s.q.ListOrgMembers(ctx, o.ID); err == nil {
			people := 0
			for _, m := range members {
				if m.Kind == "person" {
					people++
				}
			}
			invited = people > 1
		}
		if !invited {
			pending, err := s.q.ListInvitations(ctx, store.ListInvitationsParams{OrgID: o.ID})
			invited = err == nil && len(pending) > 0
		}
		g.Steps = append(g.Steps, WelcomeStep{Title: "Invita a tu equipo",
			Body:  "En Miembros creas un enlace de invitación y se lo mandas a quien quieras sumar. Quien lo abre crea su cuenta y pulsa Aceptar.",
			Check: "Se marca cuando hay otra persona en la organización o una invitación sin usar.", Done: invited,
			Action: "Invitar", Href: "/orgs/" + o.Slug + "/miembros"})
		return g, true
	}
	return WelcomeGroup{}, false
}

// projectStep es el paso del primer proyecto. Traer de git solo se ofrece con jig abierto por red.
func projectStep(done, canBring bool) WelcomeStep {
	st := WelcomeStep{Title: "Crea un proyecto", Body: "Empieza vacío o desde una plantilla.",
		Check: "Se marca cuando tu espacio o tu organización tiene un proyecto.", Done: done, Action: "Crear un proyecto", Href: "/nuevo"}
	if canBring {
		st.Title, st.Body = "Crea un proyecto o trae uno de git", st.Body+" Si ya tienes código en git, súbelo con su historia."
		st.Other, st.OtherH = "Traer de git", "/nuevo"
	}
	return st
}

const cliGroup = "Trabajar con jig"

func welcomeCounts(gs []WelcomeGroup) (done, total int) {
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
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los datos de tu cuenta", err.Error())
		return
	}
	vm := WelcomeVM{Page: s.liteUser(w, r, &u, "bienvenida", "Primeros pasos", Crumb{Label: "Primeros pasos"}), Groups: s.welcomeSteps(r.Context(), u, facts)}
	vm.Done, vm.Total = welcomeCounts(vm.Groups)
	vm.Nueva = u.CreatedAt.Valid && time.Since(u.CreatedAt.Time) < 24*time.Hour
	if visible, err := s.authz.VisibleProjects(r.Context(), actorOf(&u)); err == nil {
		vm.NoAccess = s.orgsWithoutProjects(r.Context(), u.ID, visible)
	}
	s.render(w, r, http.StatusOK, welcomePage(vm))
}

// welcomeNotice devuelve el aviso de primeros pasos de Para mirar, o nil. Solo para cuentas de menos de 30 días sin nada de actividad
// y que no dijeron «ahora no» en este navegador.
func (s *Server) welcomeNotice(r *http.Request, u store.User) *WelcomeNotice {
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
	n := &WelcomeNotice{}
	n.Done, n.Total = welcomeCounts(s.welcomeSteps(r.Context(), u, facts))
	return n
}

// welcomeHide es `POST /bienvenida/ocultar`: recuerda en este navegador que no se quiere el aviso.
func (s *Server) welcomeHide(w http.ResponseWriter, r *http.Request, _ store.User) {
	http.SetCookie(w, &http.Cookie{Name: welcomeCookie, Value: "1", Path: "/", MaxAge: 365 * 24 * 3600, HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: s.cfg.Secure()})
	http.Redirect(w, r, "/para-mirar", http.StatusSeeOther)
}

func init() {
	reserved["bienvenida"] = true
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) { s.registerBienvenida(g) })
}

func (s *Server) registerBienvenida(g *http.ServeMux) {
	g.HandleFunc("GET /bienvenida", s.needUser(s.welcome))
	g.HandleFunc("POST /bienvenida/ocultar", s.needUser(s.welcomeHide))
}

func progressText(done, total int) string {
	return strconv.Itoa(done) + " de " + strconv.Itoa(total)
}

// slugOf da un id de ancla a partir de un título corto sin tildes.
func slugOf(title string) string { return strings.ReplaceAll(strings.ToLower(title), " ", "-") }
