package web

import (
	"context"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/store"
	"jighub/internal/web/ui"
)

// Capa de comunidad (docs/diseno/COMUNIDAD.md): este archivo reúne lo común de sus pantallas: rutas, portadas resumidas de
// proyectos, estrellas, observar y los ajustes de presentación de un proyecto. Perfiles, Explorar, moderación, derivados y
// discusiones tienen su propio archivo.

// registerComunidad cuelga las rutas de comunidad de los dos mux del servidor. Cada área registra las suyas en su archivo.
func (s *Server) registerComunidad(g, p *http.ServeMux) {
	// Explorar y búsqueda
	g.HandleFunc("GET /para-empezar", s.visitorTurn(http.HandlerFunc(s.exploreStarters)))
	g.HandleFunc("GET /agentes", s.visitorTurn(http.HandlerFunc(s.publicAgentsPage))) // agentes_publicos.go
	g.HandleFunc("GET /buscar", s.textGate(s.globalSearch))
	g.HandleFunc("GET /buscar/codigo", s.globalCodeGate(s.needUser(s.globalCode)))        // codigo_global.go
	g.HandleFunc("GET /buscar/cambios", s.needUser(s.globalChanges))                      // cambios_global.go
	g.HandleFunc("GET /buscar/usos", s.usesGate(s.needUser(s.symbolUses)))                // usos.go
	g.HandleFunc("GET /buscar/definicion", s.usesGate(s.needUser(s.symbolDefinitionOut))) // definicion.go
	g.HandleFunc("GET /buscar/afectados", s.impactGate(s.needUser(s.symbolImpact)))       // impacto.go
	s.registerColecciones(g)

	s.registerModeracion(g, p)
	s.registerDerivados(p)
	s.registerDiscusiones(p)
	s.registerOrgDiscusiones(g)
	s.registerOrgHojaDeRuta(g)
	s.registerOrgDeps(g)  // deps_org.go
	s.registerOrgHitos(g) // hitos_org.go
	s.registerSecciones(p)

	// Actividad de lo que sigues y observas
	g.HandleFunc("GET /actividad", s.needUser(s.activity))
	s.registerPatrocinio(g)
	g.HandleFunc("GET /insignias", s.logrosAyuda)

	// Perfiles y relaciones
	g.HandleFunc("GET /u/{handle}", s.profileOrFeed)
	// El diseño propio del perfil (diseno.go).
	g.HandleFunc("GET /u/{handle}/diseno-doc", s.designDoc)
	g.HandleFunc("GET /u/{handle}/diseno-img/{hash}", s.designImage)
	g.HandleFunc("GET /u/{handle}/diseno-foto", s.designPhoto)
	g.HandleFunc("GET /u/{handle}/diseno-web", s.designWeb)
	g.HandleFunc("GET /u/{handle}/diseno-readme/{path...}", s.designReadme)
	g.HandleFunc("GET /ajustes/perfil/diseno", s.needUser(s.designEditor))
	g.HandleFunc("POST /ajustes/perfil/diseno", s.needUser(s.designPost))
	s.registerOrgDesign(g) // y el de la página de una organización (diseno_org.go)
	g.HandleFunc("GET /enlace", s.outLink)
	s.registerPerfilCompleto(g)
	g.HandleFunc("POST /u/{handle}/seguir", s.needUser(s.followPost))
	g.HandleFunc("POST /u/{handle}/bloquear", s.needUser(s.blockPost))
	g.HandleFunc("POST /u/{handle}/ajustes", s.needUser(s.profileFlagsPost))
	g.HandleFunc("POST /orgs/{org}/seguir", s.needUser(s.followOrgPost))
	g.HandleFunc("POST /temas/seguir", s.needUser(s.followTopicPost))
	g.HandleFunc("GET /temas.atom", s.topicAtom)
	g.HandleFunc("GET /temas", s.visitorTurn(http.HandlerFunc(s.topicsPage))) // temas_pagina.go
	g.HandleFunc("GET /ajustes/bloqueados", s.acctBlocked)
	g.HandleFunc("POST /ajustes/bloqueados/{id}/quitar", s.needUser(s.unblockPost))
	g.HandleFunc("GET /u/{handle}/presentacion", s.needUser(s.presentationPerson(false)))
	g.HandleFunc("POST /u/{handle}/presentacion", s.needUser(s.presentationPerson(true)))
	g.HandleFunc("GET /orgs/{org}/presentacion", s.needUser(s.presentationOrg(false)))
	g.HandleFunc("POST /orgs/{org}/presentacion", s.needUser(s.presentationOrg(true)))
	g.HandleFunc("POST /orgs/{org}/visibilidad", s.needUser(s.orgVisibilityPost))
	g.HandleFunc("GET /orgs/{org}/resumen", s.visitorTurn(http.HandlerFunc(s.orgPeriodPage))) // resumen_org.go
	p.HandleFunc("GET /{org}/{$}", s.cappedPage(s.orgProfile))
	p.HandleFunc("GET /{org}", s.cappedPage(s.orgProfile))

	// Portada social de un proyecto
	p.HandleFunc("POST /{org}/{proj}/estrella", s.socialProject(community.TieStar, retiresStar, s.starPost))
	p.HandleFunc("POST /{org}/{proj}/observar", s.socialProject(community.TieWatch, retiresWatch, s.watchPost))
	p.HandleFunc("GET /{org}/{proj}/comunidad", s.project(s.communityPage))
	p.HandleFunc("GET /{org}/{proj}/esperan", s.project(s.awaitingReplyPage)) // esperan.go
	p.HandleFunc("GET /{org}/{proj}/comunidad/{file}", s.project(s.communityFile))
	p.HandleFunc("GET /{org}/{proj}/comunidad/gente", s.visitorTurn(s.project(s.peoplePage)))
	p.HandleFunc("GET /{org}/{proj}/comunidad/gente/creditos.md", s.visitorTurn(s.project(s.creditsFile)))
	p.HandleFunc("POST /{org}/{proj}/comunidad/gente/reconocer", s.project(s.writer(authz.ProjectSettings, s.helpCreditSave)))
	p.HandleFunc("POST /{org}/{proj}/comunidad/gente/quitar", s.project(s.helpCreditDrop))
	p.HandleFunc("POST /{org}/{proj}/comunidad/gente/volver", s.project(s.helpCreditBack))
	p.HandleFunc("GET /{org}/{proj}/comunidad/periodo", s.visitorTurn(s.project(s.periodPage)))
	p.HandleFunc("GET /{org}/{proj}/comunidad/mantienen", s.visitorTurn(s.project(s.areasPage)))
	p.HandleFunc("GET /{org}/{proj}/ajustes/presentacion", s.project(s.presentationForm))
	p.HandleFunc("POST /{org}/{proj}/ajustes/presentacion", s.project(s.presentationSave))
}

// ---------- ayudas ----------

// visibleProjects son los proyectos que quien mira puede leer, con sus ids (para limitar cualquier cifra a lo que ve).
func (s *Server) visibleProjects(ctx context.Context, u *store.User) ([]store.Project, []uuid.UUID) {
	ps, err := s.authz.VisibleProjects(ctx, actorOf(u))
	if err != nil {
		return nil, nil
	}
	ids := make([]uuid.UUID, len(ps))
	for i, p := range ps {
		ids[i] = p.ID
	}
	return ps, ids
}

// lite arma el Page de una pantalla de proyecto que no necesita el estado vivo de jigd.
func (s *Server) lite(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User, active, title string, crumbs ...Crumb) Page {
	pg := Page{Title: title + " · " + ref.Project.Name, User: u, Proj: &ref, Active: active}
	if u != nil {
		pg.CanSettings = s.can(r.Context(), u, authz.ProjectSettings, ref)
	}
	pg.Crumbs = append([]Crumb{{Label: ref.Project.Name, Href: ref.Base()}}, crumbs...)
	pg.FlashKind, pg.Flash = s.avisoTake(w, r)
	return pg
}

// liteUser arma el Page de una pantalla de persona u organización.
func (s *Server) liteUser(w http.ResponseWriter, r *http.Request, u *store.User, active, title string, crumbs ...Crumb) Page {
	pg := Page{Title: title, User: u, Active: active, Crumbs: crumbs}
	pg.FlashKind, pg.Flash = s.avisoTake(w, r)
	return pg
}

// local acepta solo rutas locales como destino de «volver».
func local(v, fallback string) string {
	if safeReturn(v) {
		return v
	}
	return fallback
}

// comErr deja pasar el mensaje de un error de comunidad; el resto se queda como fallo nuestro.
func comErr(err error) error {
	if err != nil && community.IsUser(err) && accounts.KindOf(err) == 0 { // un cupo gastado conserva su clase: es un 429
		return errString(err.Error())
	}
	return err
}

func (s *Server) userByHandle(ctx context.Context, h string) (store.User, error) {
	return s.q.GetUserByHandle(ctx, strings.ToLower(h))
}

// ---------- portadas resumidas ----------

// CardVM es un proyecto en una lista: Explorar, una organización, las estrellas de una persona, los derivados.
type CardVM struct {
	Href        string
	Title       string // organización/proyecto (ui.FullName)
	Description string
	Topics      []string
	Stars       int
	Forks       int
	Watchers    int
	Agents      int // agentes con lands en las últimas 24 h
	Lands       int // lands que siguen, en la ventana
	Green       string
	GreenKind   string // ok | peligro | neutro
	Fork        bool
	Private     string // etiqueta de visibilidad si no es público
	Jig         string // nombre en jigd, solo si no es público
	Upstream    string // en la lista de derivados: cómo está respecto del original
	HelpWanted  int    // tareas para empezar libres; solo donde se pinta «Busca ayuda» (busca_ayuda.go)
}

func cardVM(c community.Card) CardVM {
	v := CardVM{
		Href: c.Base(), Title: ui.FullName(c.OrgSlug, c.Project.Slug), Description: c.Project.Description, Topics: c.Project.Topics,
		Stars: c.Stars, Forks: c.Forks, Watchers: c.Watchers, Agents: c.Agents24h, Lands: max(c.Lands-c.Reverts, 0), Fork: c.Project.OriginProjectID != nil,
	}
	switch {
	case c.LastRunOK != nil && *c.LastRunOK && c.LastOKAt != nil && c.SinCubrir:
		v.Green, v.GreenKind = "lo último sin probar · último verde "+ui.Rel(*c.LastOKAt), "neutro"
	case c.LastRunOK != nil && *c.LastRunOK && c.LastOKAt != nil:
		v.Green, v.GreenKind = "verde "+ui.Rel(*c.LastOKAt), "ok"
	case c.LastRunOK != nil && !*c.LastRunOK:
		v.Green, v.GreenKind = "en rojo", "peligro"
		if c.LastOKAt != nil {
			v.Green = "en rojo · último verde " + ui.Rel(*c.LastOKAt)
		}
	default:
		v.Green, v.GreenKind = "Sin pruebas todavía", "neutro"
	}
	if c.Project.Visibility != authz.VisPublic {
		v.Private, v.Jig = authz.VisibilityLabel(c.Project.Visibility), c.Project.JigdProject
	}
	return v
}

func cardVMs(cs []community.Card) []CardVM {
	out := make([]CardVM, len(cs))
	for i, c := range cs {
		out[i] = cardVM(c)
	}
	return out
}

// ---------- portada social de un proyecto ----------

// CFileVM es un archivo de comunidad para mostrar: presente (con enlace) o faltante (con su ayuda).
type CFileVM struct {
	Key     string
	Label   string
	Help    string
	Present bool
	Href    string // la página de comunidad que lo muestra
	Raw     string // el archivo en el código
	Path    string // su ruta en el tronco que lo tiene (el propio o el de `perfil`)

	// Archivo heredado del proyecto `perfil` de la organización (comunidad_estandares.go): de dónde viene; nunca se copia.
	Inherited bool
	From      string      // org/perfil
	FromHref  string      // la raíz de ese proyecto
	Src       *ProjectRef // ese proyecto
}

// OriginVM dice de dónde viene un derivado.
type OriginVM struct {
	Title string // organización/proyecto (ui.FullName)
	Href  string
	Tx    int64
	// CompareHref es «comparar con el original», para quien entró y lo ve.
	CompareHref string
	// Ahead es cuántos cambios va el original por delante (0: ninguno, o no se dice); PullHref, «Traer lo nuevo» para quien escribe.
	Ahead    int
	PullHref string
}

// SocialVM es la portada social de un proyecto público: lo que se ve sobre el código.
type SocialVM struct {
	SponsorHref string // «Patrocinar», si la organización del proyecto tiene página activa (patrocinio.go)
	Ref         ProjectRef
	LoggedIn    bool
	Stars       int
	Starred     bool
	Watchers    int
	Watch       string // "" | todo | excepciones | silencio
	Forks       int
	Topics      []string
	GreenText   string
	GreenKind   string
	Files       []CFileVM
	Origin      *OriginVM
	DiscOn      bool
	Homepage    string
	Back        string
	CanLeave    bool // tiene un acceso a su nombre, que puede dejar
	CanAsk      bool // puede pedir más acceso (accesos_peticiones.go)

	Similar  []community.SimilarProject // proyectos públicos con temas en común
	Citation bool                       // tiene CITATION.cff en la raíz

	set communitySet // la fuente de cada archivo de comunidad para quien mira
}

// socialFor arma la portada social de un proyecto con lo que hay en la base (no llama a jigd salvo para leer la licencia).
func (s *Server) socialFor(ctx context.Context, ref ProjectRef, u *store.User, tip uint64) *SocialVM {
	p := ref.Project
	v := &SocialVM{SponsorHref: s.sponsorHrefForProject(ctx, ref.Org), Ref: ref, LoggedIn: u != nil, Topics: p.Topics, DiscOn: p.DiscussionsOn, Homepage: p.Homepage, Back: ref.Base()}
	if len(p.Topics) > 0 {
		v.Similar, _ = s.com.Similar(ctx, p.ID)
	}
	if n, err := s.q.CountStars(ctx, p.ID); err == nil {
		v.Stars = int(n)
	}
	if n, err := s.q.CountWatchers(ctx, p.ID); err == nil {
		v.Watchers = int(n)
	}
	if n, err := s.q.CountPublicForksOf(ctx, p.ID); err == nil {
		v.Forks = int(n)
	}
	if u != nil {
		v.Starred, _ = s.q.IsStarred(ctx, store.IsStarredParams{UserID: u.ID, ProjectID: p.ID})
		v.Watch, _ = s.com.WatchLevel(ctx, u.ID, p.ID)
		if n, err := s.q.CountDirectProjectRoles(ctx, store.CountDirectProjectRolesParams{Project: p.ID, Member: u.ID}); err == nil {
			// Quien es dueño de la organización conserva el acceso: «dejar» no le cambiaría nada.
			role, _ := s.authz.OrgRole(ctx, authz.ActorOf(*u), ref.Org.ID)
			v.CanLeave = n > 0 && role != authz.RoleOwner
			// El botón sale a quien solo lee algo que no es público para todos; a un público ajeno no se le ofrece.
			have, _ := s.authz.ProjectRole(ctx, authz.ActorOf(*u), authz.ProjectRes(p))
			v.CanAsk = u.Kind == "person" && !p.ArchivedAt.Valid && !have.AtLeast(authz.RoleContributor) &&
				(p.Visibility != authz.VisPublic || role != authz.RoleNone || n > 0)
		}
	}
	v.set = s.communitySetOf(ctx, ref, u)
	v.Files = cfileVMs(ref, v.set)
	_, v.Citation = v.set.Root[community.CitationFile]
	if g, err := s.com.GreenOf(ctx, p.ID); err == nil {
		// Sin jig no se sabe qué cubre el @verde: vale lo último que se observó.
		st, _ := s.loadStatus(ctx, p)
		switch {
		case g.Known && g.OK:
			v.GreenText, v.GreenKind = "Verde "+ui.Rel(g.At), "ok"
		case g.Known && !redNow(g, st.Green):
			v.GreenText, v.GreenKind = "Verde", "ok"
			if g.HasOK {
				v.GreenText += " " + ui.Rel(g.LastOKAt)
			}
		case g.Known:
			v.GreenText, v.GreenKind = "En rojo", "peligro"
			if g.HasOK {
				v.GreenText += " · último verde " + ui.Rel(g.LastOKAt)
			}
		}
		if v.GreenKind == "ok" && st.pendienteSinRunner() {
			v.GreenText, v.GreenKind = "Sin probar, no hay ningún runner conectado", "neutro"
			if st.SinConexion {
				v.GreenText = "Sin probar: aquí todavía no se pueden conectar máquinas de pruebas"
			}
		}
	}
	if p.OriginProjectID != nil {
		ov := &OriginVM{}
		if o, org := s.visibleOrigin(ctx, p, u); o != nil {
			ov.Title, ov.Href = ui.FullName(org.Slug, o.Slug), "/"+org.Slug+"/"+o.Slug
			s.originAhead(ctx, ref, *o, u, ov)
			if u != nil {
				ov.CompareHref = ref.Base() + "/comparar-con"
			}
		}
		if p.OriginTx != nil {
			ov.Tx = *p.OriginTx
		}
		v.Origin = ov
	}
	return v
}

// ---------- estrellas y observar ----------

func retiresStar(r *http.Request) bool { return r.PostFormValue("accion") == "quitar" }

func retiresWatch(r *http.Request) bool {
	level := r.PostFormValue("nivel")
	return level == "dejar" || level == community.WatchOff
}

// socialProject atiende destacar y observar. Lo que no se ve es un 404 como lo que no existe, con sesión y sin ella (sin ella, en
// uno público se pide entrar), salvo que se venga a retirar la estrella o la observación propias (community.ProjectTarget).
func (s *Server) socialProject(tie community.Tie, retiring func(*http.Request) bool, h writeFn) http.HandlerFunc {
	full := s.project(s.writer(authz.ProjectRead, h))
	return func(w http.ResponseWriter, r *http.Request) {
		u, logged := s.currentUser(r)
		if !logged {
			full(w, r)
			return
		}
		if !s.formOrFail(w, r) {
			return
		}
		if retiring(r) {
			org, p, seen, err := s.com.ProjectTarget(r.Context(), authz.ActorOf(u), r.PathValue("org"), r.PathValue("proj"), tie)
			if err == nil && !seen {
				h(w, r, ProjectRef{Org: org, Project: p}, u)
				return
			}
		}
		full(w, r)
	}
}

func (s *Server) starPost(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	if !s.formOrFail(w, r) {
		return
	}
	var err error
	if r.PostFormValue("accion") == "quitar" {
		err = s.com.Unstar(r.Context(), u, ref.Project)
	} else {
		err = s.com.Star(r.Context(), u, ref.Project)
	}
	s.finish(w, r, local(r.PostFormValue("volver"), ref.Base()), comErr(err), "")
}

func (s *Server) watchPost(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	if !s.formOrFail(w, r) {
		return
	}
	level := r.PostFormValue("nivel")
	if level == "dejar" {
		level = community.WatchOff
	}
	err := s.com.Watch(r.Context(), u, ref.Project, level)
	msg := ""
	switch level {
	case community.WatchAll:
		msg = "Observas todo: además de lo importante, recibes un resumen por tarea de lo que hacen los agentes."
	case community.WatchExceptions:
		msg = "Observas solo lo importante: menciones, incidentes, reversiones y aprobaciones."
	case community.WatchNone:
		msg = "No recibirás avisos de este proyecto, salvo que te mencionen."
	default:
		msg = "Dejaste de observar este proyecto."
	}
	s.finish(w, r, local(r.PostFormValue("volver"), ref.Base()), comErr(err), msg)
}

// ---------- presentación del proyecto (descripción, temas, Explorar) ----------

// PresentationVM es el dato de Ajustes → Presentación.
type PresentationVM struct {
	ProjectSettingsVM
	Topics string
	Public bool
	// La portada que se ve en el inicio: CoverSrc vacío es la generada.
	CoverSrc, CoverFrom string
	CoverUploaded       bool
	Notice              ProjectNoticeVM // anuncio_proyecto.go
}

func (s *Server) presentationForm(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	base, _, ok := s.settingsBase(w, r, ref, u, "presentacion", "Presentación")
	if !ok {
		return
	}
	vm := PresentationVM{ProjectSettingsVM: base, Topics: strings.Join(ref.Project.Topics, ", "), Public: ref.Project.Visibility == authz.VisPublic}
	vm.Notice = s.projectNoticeForm(r.Context(), ref)
	var err error
	if vm.CoverSrc, vm.CoverFrom, vm.CoverUploaded, err = s.coverState(r.Context(), ref); err != nil {
		s.coverFail(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, presentationPage(vm))
}

func (s *Server) presentationSave(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	ctx := r.Context()
	to := ref.Base() + "/ajustes/presentacion"
	if !s.authz.Can(ctx, c.Actor, authz.ProjectSettings, authz.ProjectRes(ref.Project)) || !c.Actor.IsHuman() {
		s.fail(w, r, http.StatusForbidden, "Eso lo hace una persona que mantiene el proyecto", "Los agentes no cambian la presentación pública.")
		return
	}
	topics, err := community.NormalizeTopics(r.PostFormValue("temas"))
	if err != nil {
		s.finish(w, r, to, errString("Los temas van separados por comas: de 2 a 30 letras minúsculas sin acentos, números o guiones, hasta 12."), "")
		return
	}
	home, desc := formVal(r, "web"), formVal(r, "descripcion")
	if fault := community.PresentationFault(desc, home); fault != "" {
		s.finish(w, r, to, errString(fault), "")
		return
	}
	listed := r.PostFormValue("listar") == "on" && ref.Project.Visibility == authz.VisPublic
	err = s.q.SetProjectPresentation(ctx, store.SetProjectPresentationParams{
		ID: ref.Project.ID, Description: desc, Topics: topics, Homepage: home, Listed: listed, DiscussionsOn: ref.Project.DiscussionsOn, // se cambia en Ajustes → Secciones
	})
	if err == nil {
		s.audit.Log(ctx, audit.Event{OrgID: &ref.Org.ID, Action: "project.presentation", ResourceKind: "project", ResourceID: ref.Project.ID.String(), IP: clientIP(r)}.By(c.Actor))
	}
	s.finish(w, r, to, err, "Presentación guardada.")
}
