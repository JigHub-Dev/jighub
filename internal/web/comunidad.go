package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"unicode/utf8"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/db"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcomunidad"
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
	g.HandleFunc("GET /buscar/simbolos", s.globalCodeGate(s.needUser(s.globalSymbols)))   // simbolos_global.go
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
	g.HandleFunc("GET /orgs/{org}/visibilidad", s.needUser(s.orgVisibilityPage)) // organizaciones_privadas.go
	g.HandleFunc("POST /orgs/{org}/visibilidad", s.needUser(s.orgVisibilityPost))
	g.HandleFunc("GET /orgs/{org}/resumen", s.visitorTurn(http.HandlerFunc(s.orgPeriodPage))) // resumen_org.go
	g.HandleFunc("GET /orgs/{org}/comunidad", s.needUser(s.orgHealthPage))                    // salud_org.go
	g.HandleFunc("GET /orgs/{org}/esperan", s.needUser(s.orgAwaitingPage))                    // esperan_org.go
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
	ps, ids, _ := s.readableProjects(ctx, u)
	return ps, ids
}

// readableProjects es visibleProjects para quien tiene que distinguir «no hay ninguno» de «no se pudo leer».
func (s *Server) readableProjects(ctx context.Context, u *store.User) ([]store.Project, []uuid.UUID, error) {
	ps, err := s.authz.VisibleProjects(ctx, actorOf(u))
	if err != nil {
		return nil, nil, err
	}
	ids := make([]uuid.UUID, len(ps))
	for i, p := range ps {
		ids[i] = p.ID
	}
	return ps, ids, nil
}

// lite arma el Page de una pantalla de proyecto que no necesita el estado vivo de jigd.
func (s *Server) lite(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User, active, title string, crumbs ...vbase.Crumb) vbase.Page {
	pg := vbase.Page{Title: title + " · " + ref.Project.Name, User: u, Proj: &ref, Active: active}
	if u != nil {
		pg.CanSettings = s.can(r.Context(), u, authz.ProjectSettings, ref)
	}
	pg.Crumbs = append([]vbase.Crumb{{Label: ref.Project.Name, Href: ref.Base()}}, crumbs...)
	pg.FlashKind, pg.Flash = s.avisoTake(w, r)
	return pg
}

// liteUser arma el Page de una pantalla de persona u organización.
func (s *Server) liteUser(w http.ResponseWriter, r *http.Request, u *store.User, active, title string, crumbs ...vbase.Crumb) vbase.Page {
	pg := vbase.Page{Title: title, User: u, Active: active, Crumbs: crumbs}
	pg.FlashKind, pg.Flash = s.avisoTake(w, r)
	return pg
}

// local acepta solo rutas locales como destino de «volver».
func local(v, fallback string) string {
	if vbase.SafeReturn(v) {
		return v
	}
	return fallback
}

// comErr deja pasar el mensaje de un error de comunidad; el resto se queda como fallo nuestro.
func comErr(err error) error {
	if err != nil && community.IsUser(err) && accounts.KindOf(err) == 0 { // un cupo gastado conserva su clase: es un 429
		var say interface{ Mensaje(context.Context) string }
		if errors.As(err, &say) {
			return comSayErr{errString(err.Error()), say.Mensaje}
		}
		var con interface{ Texto() idioma.Texto }
		if errors.As(err, &con) {
			return comTextErr{errString(err.Error()), con.Texto()}
		}
		return errString(err.Error())
	}
	return err
}

// comTextErr es un errString que además lleva su texto en los dos idiomas (idioma.Mensaje lo encuentra).
type comTextErr struct {
	msg errString
	t   idioma.Texto
}

func (e comTextErr) Error() string       { return string(e.msg) }
func (e comTextErr) Texto() idioma.Texto { return e.t }

func (e comTextErr) As(target any) bool {
	p, ok := target.(*errString)
	if ok {
		*p = e.msg
	}
	return ok
}

// comSayErr es como comTextErr, para los errores que arman su frase en el idioma de quien la pide.
type comSayErr struct {
	msg errString
	say func(context.Context) string
}

func (e comSayErr) Error() string                      { return string(e.msg) }
func (e comSayErr) Mensaje(ctx context.Context) string { return e.say(ctx) }

func (e comSayErr) As(target any) bool {
	p, ok := target.(*errString)
	if ok {
		*p = e.msg
	}
	return ok
}

func (s *Server) userByHandle(ctx context.Context, h string) (store.User, error) {
	return s.q.GetUserByHandle(ctx, strings.ToLower(h))
}

// ---------- portadas resumidas ----------

func cardVMIn(ctx context.Context, c community.Card) vbase.CardVM {
	v := vbase.CardVM{
		Href: c.Base(), Title: ui.FullName(c.OrgSlug, c.Project.Slug), Description: c.Project.Description, Topics: c.Project.Topics,
		Stars: c.Stars, Forks: c.Forks, Watchers: c.Watchers, Agents: c.Agents24h, Lands: max(c.Lands-c.Reverts, 0), Fork: c.Project.OriginProjectID != nil,
	}
	switch {
	case c.LastRunOK != nil && *c.LastRunOK && c.LastOKAt != nil && c.SinCubrir:
		v.Green, v.GreenKind = textos.ComunidadGenteVerdeSinCubrir.T(ctx, vbase.RelIn(ctx, *c.LastOKAt)), "neutro"
	case c.LastRunOK != nil && *c.LastRunOK && c.LastOKAt != nil:
		v.Green, v.GreenKind = textos.ComunidadGenteVerde.T(ctx, vbase.RelIn(ctx, *c.LastOKAt)), "ok"
	case c.LastRunOK != nil && *c.LastRunOK && !c.SinCubrir: // una roja ya superada, sin ninguna corrida verde que fechar
		v.Green, v.GreenKind = textos.ComunidadGenteVerdeSolo.T(ctx), "ok"
	case c.LastRunOK != nil && !*c.LastRunOK:
		v.Green, v.GreenKind = textos.ComunidadGenteEnRojo.T(ctx), "peligro"
		if c.LastOKAt != nil {
			v.Green = textos.ComunidadGenteEnRojoUltimo.T(ctx, vbase.RelIn(ctx, *c.LastOKAt))
		}
	default:
		v.Green, v.GreenKind = textos.ComunidadGenteSinPruebas.T(ctx), "neutro"
	}
	if c.Project.Visibility != authz.VisPublic {
		v.Private, v.Jig = textos.ComunPrivado.T(ctx), c.Project.JigdProject
		if c.Project.Visibility == authz.VisInternal {
			v.Private = textos.ComunidadGenteVisInterno.T(ctx)
		}
	}
	return v
}

// cardVMs es cardVMsIn en español.
func cardVMs(cs []community.Card) []vbase.CardVM {
	return cardVMsIn(idioma.ConPeticion(context.Background(), idioma.ES), cs)
}

func cardVMsIn(ctx context.Context, cs []community.Card) []vbase.CardVM {
	out := make([]vbase.CardVM, len(cs))
	for i, c := range cs {
		out[i] = cardVMIn(ctx, c)
	}
	return out
}

// ---------- portada social de un proyecto ----------

// socialFor arma la portada social de un proyecto con lo que hay en la base (no llama a jigd salvo para leer la licencia).
func (s *Server) socialFor(ctx context.Context, ref vbase.ProjectRef, u *store.User, tip uint64) *vbase.SocialVM {
	p := ref.Project
	v := &vbase.SocialVM{Ref: ref, LoggedIn: u != nil, Topics: p.Topics, DiscOn: p.DiscussionsOn, Homepage: p.Homepage, Back: ref.Base()}
	// Lo que se pide a la base no depende entre sí: va junto (db.Juntas). Lo que falle se queda en cero, y si es una cifra la
	// portada no la enseña.
	var countsUnread atomic.Bool
	count := func(out *int, ask func(context.Context, uuid.UUID) (int64, error)) func(context.Context) error {
		return func(ctx context.Context) error {
			n, err := ask(ctx, p.ID)
			if err != nil {
				slog.WarnContext(ctx, "no se pudo leer una cifra del proyecto", "proyecto", p.ID, "error", err)
				countsUnread.Store(true)
				return nil
			}
			*out = int(n)
			return nil
		}
	}
	var g community.Green
	var greenErr error
	reads := []func(context.Context) error{count(&v.Stars, s.q.CountStars), count(&v.Watchers, s.q.CountWatchers), count(&v.Forks, s.q.CountPublicForksOf),
		func(ctx context.Context) error { v.SponsorHref = s.sponsorHrefForProject(ctx, ref.Org); return nil },
		func(ctx context.Context) error {
			v.Set = s.communitySetOf(ctx, ref, u)
			v.Files = cfileVMsIn(ctx, ref, v.Set)
			_, v.Citation = v.Set.Root[community.CitationFile]
			return nil
		},
		func(ctx context.Context) error { g, greenErr = s.com.GreenOf(ctx, p.ID); return nil },
	}
	if len(p.Topics) > 0 {
		reads = append(reads, func(ctx context.Context) error { v.Similar, _ = s.com.Similar(ctx, p.ID); return nil })
	}
	if u != nil {
		reads = append(reads, func(ctx context.Context) error {
			v.Starred, _ = s.q.IsStarred(ctx, store.IsStarredParams{UserID: u.ID, ProjectID: p.ID})
			if v.Starred {
				v.StarLists, _ = s.com.StarredLists(ctx, u.ID, p.ID)
			}
			return nil
		}, func(ctx context.Context) error {
			v.Watch, _ = s.com.WatchLevel(ctx, u.ID, p.ID)
			return nil
		}, func(ctx context.Context) error {
			// Lo público lo deriva cualquiera que lo vea; lo demás pide permiso en el original.
			v.NoDerive = p.Visibility != authz.VisPublic && !s.canDerive(ctx, *u, ref)
			return nil
		}, func(ctx context.Context) error {
			n, err := s.q.CountDirectProjectRoles(ctx, store.CountDirectProjectRolesParams{Project: p.ID, Member: u.ID})
			if err != nil {
				return nil
			}
			// Quien es dueño de la organización conserva el acceso: «dejar» no le cambiaría nada.
			role, _ := s.authz.OrgRole(ctx, authz.ActorOf(*u), ref.Org.ID)
			v.CanLeave = n > 0 && role != authz.RoleOwner
			// El botón sale a quien solo lee algo que no es público para todos; a un público ajeno no se le ofrece.
			have, _ := s.authz.ProjectRole(ctx, authz.ActorOf(*u), authz.ProjectRes(p))
			v.CanAsk = u.Kind == "person" && !p.ArchivedAt.Valid && !have.AtLeast(authz.RoleContributor) &&
				(p.Visibility != authz.VisPublic || role != authz.RoleNone || n > 0)
			return nil
		})
	}
	_ = db.Juntas(ctx, reads...)
	v.CountsUnread = countsUnread.Load()
	if greenErr == nil {
		// Sin jig no se sabe qué cubre el @verde: vale lo último que se observó.
		st, _ := s.loadStatus(ctx, p)
		switch {
		case g.Known && g.OK:
			v.GreenText, v.GreenKind = textos.ComunidadGenteVerdeMay.T(ctx, vbase.RelIn(ctx, g.At)), "ok"
		case g.Known && !redNow(g, st.Green):
			v.GreenText, v.GreenKind = textos.ComunidadGenteVerdeSolo.T(ctx), "ok"
			if g.HasOK {
				v.GreenText = textos.ComunidadGenteVerdeMay.T(ctx, vbase.RelIn(ctx, g.LastOKAt))
			}
		case g.Known:
			v.GreenText, v.GreenKind = textos.ComunidadGenteEnRojoMay.T(ctx), "peligro"
			if g.HasOK {
				v.GreenText += textos.ComunidadGenteUltimoVerde.T(ctx, vbase.RelIn(ctx, g.LastOKAt))
			}
		}
		if v.GreenKind == "ok" && st.PendienteSinRunner() {
			v.GreenText, v.GreenKind = textos.ComunidadGenteSinRunner.T(ctx), "neutro"
			if st.SinConexion {
				v.GreenText = textos.ComunidadGenteSinConexionPruebas.T(ctx)
			}
		}
	}
	if p.OriginProjectID != nil {
		ctx := db.Sola(ctx) // ponerse al día puede escribir y preguntar a jig: fuera de todo lote
		ov := &vbase.OriginVM{}
		if o, org := s.visibleOrigin(ctx, p, u); o != nil {
			ov.Title, ov.Href = ui.FullName(org.Slug, o.Slug), "/"+org.Slug+"/"+o.Slug
			s.originAhead(ctx, ref, *o, u, ov)
			if u != nil {
				ov.CompareHref = ref.Base() + "/comparar-con"
				if tip == 0 || p.OriginTx == nil || int64(tip) > *p.OriginTx { // recién derivado no hay qué proponer
					ov.ProposeHref = s.proposeOriginHref(ctx, ref, u, *o, *org)
				}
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
				h(w, r, vbase.ProjectRef{Org: org, Project: p}, u)
				return
			}
		}
		full(w, r)
	}
}

func (s *Server) starPost(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	if !s.formOrFail(w, r) {
		return
	}
	var err error
	if r.PostFormValue("accion") == "quitar" {
		_, err = s.com.Unstar(r.Context(), u, ref.Project)
	} else {
		err = s.com.Star(r.Context(), u, ref.Project)
	}
	s.finish(w, r, local(r.PostFormValue("volver"), ref.Base()), comErr(err), "")
}

func (s *Server) watchPost(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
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
		msg = textos.ComunidadGenteObservaTodo.T(r.Context())
	case community.WatchExceptions:
		msg = textos.ComunidadGenteObservaImportante.T(r.Context())
	case community.WatchNone:
		msg = textos.ComunidadGenteObservaNada.T(r.Context())
	default:
		msg = textos.ComunidadGenteObservaDejaste.T(r.Context())
	}
	s.finish(w, r, local(r.PostFormValue("volver"), ref.Base()), comErr(err), msg)
}

// ---------- presentación del proyecto (descripción, temas, Explorar) ----------

func (s *Server) presentationForm(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	base, _, ok := s.settingsBase(w, r, ref, u, "presentacion", textos.ComunidadGenteProyectoPresentacion.T(r.Context()))
	if !ok {
		return
	}
	vm := vbase.PresentationVM{ProjectSettingsVM: base, Topics: strings.Join(ref.Project.Topics, ", ")}
	vm.Notice = s.projectNoticeForm(r.Context(), ref)
	var err error
	if vm.ShareFrom, vm.ShareSrc, vm.ShareToggle, err = s.shareState(r.Context(), ref); err != nil {
		s.logErr(r, err) // sin ella los ajustes salen como siempre
	}
	if vm.CoverSrc, vm.CoverFrom, vm.CoverUploaded, err = s.coverState(r.Context(), ref); err != nil {
		s.coverFail(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, vcomunidad.PresentationPage(vm))
}

func (s *Server) presentationSave(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	ctx := r.Context()
	to := ref.Base() + "/ajustes/presentacion"
	if !s.authz.Can(ctx, c.Actor, authz.ProjectSettings, authz.ProjectRes(ref.Project)) || !c.Actor.IsHuman() {
		s.fail(w, r, http.StatusForbidden, textos.ComunidadGentePresentacionSoloPersona.T(ctx), textos.ComunidadGentePresentacionNoAgentes.T(ctx))
		return
	}
	topics, err := community.NormalizeTopics(r.PostFormValue("temas"))
	if err != nil {
		s.finish(w, r, to, errString(textos.ComunidadGenteTemasMal.T(ctx)), "")
		return
	}
	home, desc := formVal(r, "web"), formVal(r, "descripcion")
	if fault := community.PresentationFault(desc, home); fault != "" {
		if utf8.RuneCountInString(desc) > community.PresentationDescMax {
			fault = textos.ComunidadGenteDescLarga.T(ctx)
		} else {
			fault = textos.ComunidadGenteWebMal.T(ctx)
		}
		s.finish(w, r, to, errString(fault), "")
		return
	}
	err = s.q.SetProjectPresentation(ctx, store.SetProjectPresentationParams{
		ID: ref.Project.ID, Description: desc, Topics: topics, Homepage: home, DiscussionsOn: ref.Project.DiscussionsOn, // se cambia en Ajustes → Secciones
	})
	if err == nil {
		s.audit.Log(ctx, audit.Event{OrgID: &ref.Org.ID, Action: "project.presentation", ResourceKind: "project", ResourceID: ref.Project.ID.String(), IP: clientIP(r)}.By(c.Actor))
	}
	s.finish(w, r, to, err, textos.ComunidadGentePresentacionGuardada.T(ctx))
}
