package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/card"
	"jighub/internal/community"
	"jighub/internal/db"
	"jighub/internal/idioma"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcomunidad"
)

func personRef(handle, name, kind string) vbase.PersonRef {
	return vbase.PersonRef{Handle: handle, DisplayName: name, Kind: kind, Href: "/u/" + handle}
}

// canSeeProfile decide quién ve un perfil (community.CanSeeProfile, la misma regla que la API).
func (s *Server) canSeeProfile(ctx context.Context, viewer *store.User, who store.User) bool {
	return s.com.CanSeeProfile(ctx, actorOf(viewer), who)
}

// targetFail responde a un objetivo que community no resolvió: lo que no se ve y lo que no existe dan la misma página.
func (s *Server) targetFail(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, community.ErrNotSeen) {
		s.notFound(w, r)
		return
	}
	slog.Error("no se pudo resolver el objetivo", "ruta", r.URL.Path, "error", err)
	s.fail(w, r, http.StatusInternalServerError, textos.ComunidadGenteFalloOperacion.T(r.Context()), textos.ComunidadGenteFalloNuestro.T(r.Context()))
}

// orgBound dice si el agente responde por una organización privada (community.AgentReach): no sale de ella.
func (s *Server) orgBound(ctx context.Context, who store.User) bool {
	return errors.Is(s.com.AgentReach(ctx, who, uuid.Nil), community.ErrAgentPrivateOrg)
}

// listed es listable para una cuenta concreta: un agente de una organización privada no aparece aunque tenga el perfil activado.
func (s *Server) listed(ctx context.Context, kind string, hidden, agentPublic bool, responsibleOrg *uuid.UUID) bool {
	if kind == "agent" {
		return s.com.AgentListed(ctx, agentPublic, responsibleOrg)
	}
	return listable(kind, hidden, agentPublic)
}

func listable(kind string, hidden, agentPublic bool) bool {
	if kind == "agent" {
		return agentPublic
	}
	return !hidden
}

func (s *Server) profile(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	viewer, logged := s.currentUser(r)
	var up *store.User
	if logged {
		up = &viewer
	}
	who, err := s.userByHandle(ctx, r.PathValue("handle"))
	if err != nil || !s.canSeeProfile(ctx, up, who) {
		s.notFound(w, r)
		return
	}
	vm := vbase.PublicProfileVM{Who: who, IsAgent: who.Kind == "agent", Tab: r.URL.Query().Get("pestana"), AgentFilter: agentFilterOf(r)}
	vm.Page = s.liteUser(w, r, up, "", who.DisplayName, vbase.Crumb{Label: textos.ComunidadGentePersonas.T(ctx), Href: "/buscar?tipo=personas"}, vbase.Crumb{Label: who.Handle})
	if vm.IsAgent {
		vm.Page.Crumbs[0] = vbase.Crumb{Label: textos.ComunAgentes.T(ctx), Href: "/buscar?tipo=personas"}
	}
	vm.Self = up != nil && up.ID == who.ID
	// Cuentas cuyos lands se cuentan: la persona y sus agentes (el responsable responde por todos), o solo el agente.
	fam := []store.User{who}
	if !vm.IsAgent {
		if fam, err = s.com.Family(ctx, who.ID); err != nil {
			s.fail(w, r, http.StatusInternalServerError, textos.ComunidadGentePerfilNoLeido.T(ctx), idioma.Mensaje(ctx, err))
			return
		}
	}
	handles := s.com.JigNames(ctx, fam)
	projects, ids := s.profileVisible(ctx, up, who, fam, handles)
	byID := map[uuid.UUID]store.Project{}
	for _, p := range projects {
		byID[p.ID] = p
	}

	// Quién responde por un agente: siempre se muestra.
	if vm.IsAgent {
		vm.Responsible = s.responsibleOf(ctx, who)
	}
	if up != nil {
		actor := authz.ActorOf(*up)
		if vm.IsAgent {
			vm.CanManage = s.authz.Can(ctx, actor, authz.AgentManage, authz.AgentRes(who))
			vm.OrgBound = vm.CanManage && s.orgBound(ctx, who)
		} else {
			vm.CanManage = vm.Self
		}
		vm.CanFollow = !vm.Self && community.Root(*up) != community.Root(who)
		vm.CanBlock = vm.CanFollow
		vm.Follows, _ = s.q.IsFollowingUser(ctx, store.IsFollowingUserParams{FollowerID: up.ID, FolloweeUserID: &who.ID})
		if !vm.Self {
			vm.FollowsMe, _ = s.q.IsFollowingUser(ctx, store.IsFollowingUserParams{FollowerID: who.ID, FolloweeUserID: &up.ID})
		}
		if vm.CanBlock {
			bl, _ := s.q.ListUserBlocks(ctx, community.Root(*up))
			for _, b := range bl {
				if b.ID == community.Root(who) {
					vm.BlockedByMe = true
				}
			}
		}
		if vm.Self || up.IsInstanceAdmin {
			vm.ShowRep = true
			if rep, err := s.com.Reputation(ctx, community.Root(who)); err == nil {
				vm.Rep = rep
				vm.Quotas = community.QuotasFor(rep.Level)
			}
		}
	}
	s.loadProfileExtras(ctx, &vm, who, projects)
	if n, err := s.q.CountFollowersOfUser(ctx, &who.ID); err == nil {
		vm.Followers = int(n)
	}
	if n, err := s.q.CountFollowingOfUser(ctx, who.ID); err == nil {
		vm.Following = int(n)
	}

	vm.PhotoHash = s.photosNow(ctx)[strings.ToLower(who.Handle)].Hash
	// Diseño propio: en el resumen, salvo que quien mira pida el normal (y eso se recuerda).
	vm.HasDesign = s.designShown(ctx, who)
	designed := vm.HasDesign && s.wantsDesign(w, r)
	vm.Joined = desdeEn(ctx, who.CreatedAt.Time)
	switch {
	case vm.Self:
		vm.EditHref = "/ajustes/perfil"
	case vm.IsAgent && vm.CanManage:
		vm.EditHref = s.agentHref(ctx, who)
	}
	s.profileIdentity(ctx, &vm, up, who, fam, ids)
	if vm.Tab == "destacados" {
		if vm.StarText = strings.TrimSpace(r.URL.Query().Get("q")); len([]rune(vm.StarText)) > 80 {
			vm.StarText = string([]rune(vm.StarText)[:80])
		}
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("pagina"))
	s.profileStars(ctx, &vm, who, ids, page)
	vm.ProjectCards = s.cardsInOrder(ctx, s.profileProjects(ctx, who, handles, projects, ids))
	if vm.Self && s.com != nil { // los temas que sigue no se publican
		vm.Topics, _ = s.com.FollowedTopics(ctx, who.ID)
	}
	if up == nil && r.URL.RawQuery != "" { // las pestañas y los filtros son vistas del mismo perfil
		s.linkCanonical(w, "/u/"+who.Handle)
	}
	var stats *community.PersonStats // las del resumen, que las insignias no vuelven a contar
	switch vm.Tab {
	case "proyectos", "destacados":
	case "seguidores", "siguiendo":
		s.profilePeople(ctx, &vm, who)
	default:
		vm.Tab = "resumen"
		vm.Intro = s.accountIntro(ctx, up, who)
		s.profileSummary(ctx, &vm, who, fam, handles, ids, byID)
		stats = &vm.Stats
		if vm.Self {
			vm.CanUploadPhoto = s.cfg.PhotoUpload
			vm.Todo = profileTodo(ctx, &vm)
		}
	}
	vm.Logros = s.logrosOf(ctx, who, fam, projects, ids, stats)
	// «Cuenta desde» repite «Se unió en», que ya está arriba.
	vm.Logros = slices.DeleteFunc(vm.Logros, func(l vbase.LogroVM) bool { return l.Key == "cuenta-desde" })
	if vm.AgentFilter.On && (vm.Tab == "seguidores" || vm.Tab == "siguiendo") {
		vm.People = dropAgents(vm.People)
	}
	vm.People, vm.Agents = s.withStatus(ctx, vm.People), s.withStatus(ctx, vm.Agents)
	if vm.Tab == "resumen" {
		desc := strings.TrimSpace(who.Bio)
		if desc == "" {
			desc = textos.ComunidadGentePerfilDesc.T(ctx, who.DisplayName, textos.ComunidadGentePerfilDescLands.T(ctx, vm.Stats.Kept), textos.ComunidadGentePerfilDescProyectos.T(ctx, vm.ProjectsN))
			if vm.HasGreen {
				desc += textos.ComunidadGentePerfilDescVerde.T(ctx, vm.GreenPct)
			}
		}
		vm.Meta = s.metaProfile(ctx, up, who, desc, vm.Stats)
	}
	if designed && vm.Tab == "resumen" {
		s.render(w, r, http.StatusOK, vbase.DesignedProfilePage(vm))
		return
	}
	s.render(w, r, http.StatusOK, vcomunidad.PublicProfilePage(vm))
}

// profileIdentity llena lo de la columna de identidad, que sale en todas las pestañas.
func (s *Server) profileIdentity(ctx context.Context, vm *vbase.PublicProfileVM, up *store.User, who store.User, fam []store.User, ids []uuid.UUID) {
	vm.Sponsor = s.sponsorBoxFor(ctx, who)
	if vm.IsAgent {
		vm.Models, _ = s.com.Models(ctx, who.Handle, ids)
		vm.Declared = who.DeclaredModel
		return
	}
	for _, a := range fam[1:] {
		if a.AgentPublic && !a.DisabledAt.Valid || vm.CanManage {
			ref := personRef(a.Handle, a.DisplayName, "agent")
			if !a.AgentPublic {
				ref.Note = textos.ComunidadGentePerfilPrivado.T(ctx)
			}
			vm.Agents = append(vm.Agents, ref)
		}
	}
	// Solo las que la persona activó (o creó): que otro la sume no la pone en su perfil.
	if ms, err := s.q.ListOrgsOnProfile(ctx, who.ID); err == nil {
		for _, m := range ms {
			if vm.Self || s.orgShown(ctx, store.Organization{ID: m.ID}, up) {
				vm.Orgs = append(vm.Orgs, vbase.PersonRef{Handle: m.Slug, DisplayName: m.Name, Kind: "org", Href: "/" + m.Slug})
			}
		}
	}
}

func (s *Server) profileSummary(ctx context.Context, vm *vbase.PublicProfileVM, who store.User, fam []store.User, handles []string, ids []uuid.UUID, byID map[uuid.UUID]store.Project) {
	vm.Stats, _ = s.com.Stats(ctx, handles, ids)
	vm.GreenPct, vm.HasGreen = vm.Stats.GreenPct()
	vm.ProjectsN = vm.Stats.Projects
	users := make([]uuid.UUID, len(fam))
	for i, u := range fam {
		users[i] = u.ID
	}
	vm.Merged, _ = s.com.MergedProposals(ctx, users, ids)
	orgs := map[uuid.UUID]store.Organization{}
	orgOf := func(id uuid.UUID) store.Organization {
		o, ok := orgs[id]
		if !ok {
			o, _ = s.q.GetOrg(ctx, id)
			orgs[id] = o
		}
		return o
	}
	work, _ := s.com.Recent(ctx, handles, ids, 60, 10)
	s.titleWork(ctx, work)
	for _, wk := range work {
		p := byID[wk.ProjectID]
		o := orgOf(p.OrgID)
		base := "/" + o.Slug + "/" + p.Slug
		vm.Work = append(vm.Work, vbase.WorkVM{Project: ui.FullName(o.Slug, p.Slug), Href: base, Task: wk.Task, Motive: wk.Motive, Lands: wk.Lands, Kept: wk.Kept, Reverted: wk.Reverted,
			At: wk.Last, Agents: wk.Agents, TxHref: workHref(base, wk.Task, wk.LastTx)})
	}
	vm.Cal = s.profileCalendar(ctx, fam, handles, ids)
}

// propTask es la tarea de un land de la rama de una propuesta (internal/proposals/troncos.go).
var propTask = regexp.MustCompile(`^Propuesta #([0-9]+), versión [0-9]+$`) // idioma: no

// workHref lleva a lo que se ve: un land de una propuesta vive en su rama y no tiene página de cambio.
func workHref(base, task string, tx int64) string {
	if m := propTask.FindStringSubmatch(task); m != nil {
		return base + "/propuestas/" + m[1]
	}
	return base + "/cambio/" + strconv.FormatInt(tx, 10)
}

// starPageSize son los destacados por página del perfil.
const starPageSize = 30

// profileStars pone en el perfil los destacados que quien mira puede ver: StarsCount los cuenta todos y Starred trae la
// página pedida de los que casan con StarText.
func (s *Server) profileStars(ctx context.Context, vm *vbase.PublicProfileVM, who store.User, visible []uuid.UUID, page int) {
	ids, _ := s.q.ListStarredAmong(ctx, store.ListStarredAmongParams{UserID: who.ID, Projects: visible})
	vm.StarsCount = len(ids)
	found, err := s.com.SearchAmong(ctx, ids, vm.StarText)
	if err != nil {
		slog.WarnContext(ctx, "no se pudo buscar entre los destacados", "cuenta", who.Handle, "error", err)
		return
	}
	page = min(max(page, 1), 1+(max(len(found), 1)-1)/starPageSize)
	from := (page - 1) * starPageSize
	href := func(p int) string {
		v := url.Values{"pestana": {"destacados"}}
		if vm.StarText != "" {
			v.Set("q", vm.StarText)
		}
		if p > 1 {
			v.Set("pagina", strconv.Itoa(p))
		}
		return "/u/" + who.Handle + "?" + v.Encode()
	}
	if page > 1 {
		vm.StarPrev = href(page - 1)
	}
	if from+starPageSize < len(found) {
		vm.StarNext = href(page + 1)
	}
	vm.Starred = s.cardsInOrder(ctx, found[from:min(from+starPageSize, len(found))])
}

func (s *Server) profilePeople(ctx context.Context, vm *vbase.PublicProfileVM, who store.User) {
	list := s.com.Following
	if vm.Tab == "seguidores" {
		list = s.com.Followers
	}
	entries, err := list(ctx, actorOf(vm.User), who.ID)
	if err != nil {
		slog.WarnContext(ctx, "no se pudo leer la lista de seguidores o seguidos", "cuenta", who.Handle, "error", err)
		return
	}
	for _, e := range entries {
		if e.Kind == "org" {
			vm.People = append(vm.People, vbase.PersonRef{Handle: e.Handle, DisplayName: e.DisplayName, Kind: "org", Href: "/" + e.Handle})
			continue
		}
		vm.People = append(vm.People, personRef(e.Handle, e.DisplayName, e.Kind))
	}
}

func (s *Server) responsibleOf(ctx context.Context, a store.User) *vbase.ResponsibleVM {
	switch {
	case a.ResponsibleUserID != nil:
		if u, err := s.q.GetUser(ctx, *a.ResponsibleUserID); err == nil {
			rv := &vbase.ResponsibleVM{Name: u.DisplayName, Kind: "person", Handle: u.Handle}
			if !u.ProfileHidden {
				rv.Href = "/u/" + u.Handle
			}
			return rv
		}
	case a.ResponsibleOrgID != nil:
		if o, err := s.q.GetOrg(ctx, *a.ResponsibleOrgID); err == nil {
			return &vbase.ResponsibleVM{Name: o.Name, Kind: "org", Handle: o.Slug, Href: "/" + o.Slug}
		}
	}
	return &vbase.ResponsibleVM{Name: textos.ComunidadGenteResponsableDesconocido.T(ctx), Kind: "person"}
}

// ---------- acciones sobre un perfil ----------

func (s *Server) followPost(w http.ResponseWriter, r *http.Request, u store.User) {
	if !s.formOrFail(w, r) {
		return
	}
	ctx := r.Context()
	to := "/u/" + r.PathValue("handle")
	quitar := r.PostFormValue("accion") == "quitar"
	tie := community.TieNone
	if quitar {
		tie = community.TieFollow
	}
	who, _, err := s.com.AccountTarget(ctx, authz.ActorOf(u), r.PathValue("handle"), tie)
	if err != nil {
		s.targetFail(w, r, err)
		return
	}
	if quitar {
		err = s.com.UnfollowUser(ctx, u.ID, who.ID)
		s.finish(w, r, to, err, "")
		return
	}
	err = s.com.FollowUser(ctx, u, who)
	msg := textos.ComunidadGentePerfilSigues.T(ctx, who.Handle)
	s.finish(w, r, to, comErr(err), msg)
}

func (s *Server) followOrgPost(w http.ResponseWriter, r *http.Request, u store.User) {
	if !s.formOrFail(w, r) {
		return
	}
	ctx := r.Context()
	accion := r.PostFormValue("accion")
	quitar := accion == "quitar"
	tie := community.TieNone
	if quitar || accion == "sin-anuncios" { // retirar lo propio vale aunque ya no se vea
		tie = community.TieFollow
	}
	org, _, err := s.com.OrgTarget(ctx, authz.ActorOf(u), r.PathValue("org"), tie)
	if err != nil {
		s.targetFail(w, r, err)
		return
	}
	to := "/" + org.Slug
	if quitar {
		s.finish(w, r, to, s.com.UnfollowOrg(ctx, u.ID, org.ID), "")
		return
	}
	switch accion {
	case "sin-anuncios":
		s.finish(w, r, to, s.com.SetOrgAnnouncements(ctx, u.ID, org.ID, false), textos.ComunidadGentePerfilSinAnuncios.T(ctx))
		return
	case "anuncios":
		err := comErr(s.com.FollowOrg(ctx, u, org.ID))
		if err == nil {
			err = s.com.SetOrgAnnouncements(ctx, u.ID, org.ID, true)
		}
		s.finish(w, r, to, err, textos.ComunidadGentePerfilConAnuncios.T(ctx, org.Name))
		return
	}
	s.finish(w, r, to, comErr(s.com.FollowOrg(ctx, u, org.ID)), textos.ComunidadGentePerfilSiguesOrg.T(ctx, org.Name))
}

func (s *Server) blockPost(w http.ResponseWriter, r *http.Request, u store.User) {
	if !s.formOrFail(w, r) {
		return
	}
	ctx := r.Context()
	to := "/u/" + r.PathValue("handle")
	quitar := r.PostFormValue("accion") == "quitar"
	tie := community.TieNone
	if quitar {
		tie = community.TieBlock
	}
	who, _, err := s.com.AccountTarget(ctx, authz.ActorOf(u), r.PathValue("handle"), tie)
	if err != nil {
		s.targetFail(w, r, err)
		return
	}
	if u.Kind == "agent" {
		s.finish(w, r, to, errString(textos.ComunidadGentePerfilBloqueoPersona.T(ctx)), "")
		return
	}
	if quitar {
		s.finish(w, r, to, s.com.UnblockUser(ctx, u, community.Root(who)), textos.ComunidadGentePerfilYaNoBloqueada.T(ctx, who.Handle))
		return
	}
	s.finish(w, r, to, comErr(s.com.BlockUser(ctx, u, who)), textos.ComunidadGentePerfilBloqueaste.T(ctx, who.Handle))
}

func (s *Server) profileFlagsPost(w http.ResponseWriter, r *http.Request, u store.User) {
	if !s.formOrFail(w, r) {
		return
	}
	ctx := r.Context()
	who, err := s.userByHandle(ctx, r.PathValue("handle"))
	to := "/u/" + r.PathValue("handle")
	if err != nil {
		s.notFound(w, r)
		return
	}
	actor := authz.ActorOf(u)
	// Un perfil que no se ve ni se administra responde como uno que no existe, no con un «no es tuyo».
	if !s.canSeeProfile(ctx, &u, who) && !(who.Kind == "agent" && s.authz.Can(ctx, actor, authz.AgentManage, authz.AgentRes(who))) {
		s.notFound(w, r)
		return
	}
	hidden, public, model := who.ProfileHidden, who.AgentPublic, who.DeclaredModel
	if who.Kind == "agent" {
		if !actor.IsHuman() || !s.authz.Can(ctx, actor, authz.AgentManage, authz.AgentRes(who)) {
			s.fail(w, r, http.StatusForbidden, textos.ComunidadGentePerfilAgenteDecide.T(ctx), textos.ComunidadGentePerfilAgenteActiva.T(ctx))
			return
		}
		public = r.PostFormValue("publico") == "on"
		model = formVal(r, "modelo")
		if public && !who.AgentPublic && s.orgBound(ctx, who) {
			s.finish(w, r, to, errString(textos.ComunidadGentePerfilAgenteOrgPrivada.T(ctx)), "")
			return
		}
		if len([]rune(model)) > 80 {
			s.finish(w, r, to, errString(textos.ComunidadGentePerfilModeloCorto.T(ctx)), "")
			return
		}
	} else {
		if who.ID != u.ID {
			s.fail(w, r, http.StatusForbidden, textos.ComunidadGentePerfilDeOtra.T(ctx), textos.ComunidadGentePerfilCadaQuien.T(ctx))
			return
		}
		hidden = r.PostFormValue("oculto") == "on"
	}
	err = s.q.SetUserProfileFlags(ctx, store.SetUserProfileFlagsParams{ID: who.ID, ProfileHidden: hidden, AgentPublic: public, DeclaredModel: model})
	s.finish(w, r, to, err, textos.ComunidadGentePerfilActualizado.T(ctx))
}

// ---------- organización ----------

func (s *Server) orgProfile(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	viewer, logged := s.currentUser(r)
	var up *store.User
	if logged {
		up = &viewer
	}
	org, err := s.q.GetOrgBySlug(ctx, r.PathValue("org"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	// El espacio personal es de una persona: su página es el perfil.
	if owner, err := s.q.GetPersonalSpaceOwner(rls.Maintenance(ctx, "página de un espacio personal: de quién es"), org.ID); err == nil { // idioma: no
		if who, err := s.q.GetUser(ctx, owner); err == nil && s.canSeeProfile(ctx, up, who) {
			http.Redirect(w, r, "/u/"+who.Handle, http.StatusFound)
			return
		}
	}
	vm := vbase.OrgProfileVM{Org: org, LoggedIn: logged, AgentFilter: agentFilterOf(r)}
	// Las lecturas van juntas (db.Juntas): las de una misma función son seguidas y marcan cuántas idas hace la página.
	var shownAll, shownMine, announce bool
	var pub []store.Project
	read := []func(context.Context) error{
		func(ctx context.Context) error { shownAll = s.orgShown(ctx, org, nil); return nil },
		func(ctx context.Context) error {
			pub, _ = s.q.ListPublicProjectsOfOrg(ctx, org.ID)
			// Ni en la cuenta que se comparte ni en las listas: lo retirado, lo que está en duda y lo cerrado al restaurar.
			pub = slices.DeleteFunc(pub, authz.Hidden)
			return nil
		},
		func(ctx context.Context) error { announce = s.announceFeeds(ctx); return nil },
	}
	if up != nil {
		read = append(read,
			func(ctx context.Context) error {
				_, err := s.q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: org.ID, UserID: up.ID})
				vm.IsMember = err == nil
				return nil
			},
			func(ctx context.Context) error { shownMine = s.orgShown(ctx, org, up); return nil })
	}
	_ = db.Juntas(ctx, read...)
	if up == nil {
		shownMine = shownAll
	}
	// «Como lo ve alguien de fuera» solo quita: el contenido se arma sin cuenta y la cabecera sigue siendo la de quien mira.
	seen := up
	if vm.IsMember && shownAll {
		vm.PreviewHref = "/" + org.Slug + "?como=publico"
		if r.URL.Query().Get("como") == "publico" {
			vm.Preview, vm.IsMember, up, shownMine = true, false, nil, shownAll
		}
	}
	if !shownMine { // la misma regla que seguirla y sus listas (internal/community/visibilidad.go)
		s.notFound(w, r)
		return
	}
	vm.Page = s.liteUser(w, r, seen, "", org.Name, vbase.Crumb{Label: textos.ComunOrganizaciones.T(ctx)}, vbase.Crumb{Label: org.Name})
	if shownAll && announce {
		vm.FeedHref = "/orgs/" + org.Slug + "/actividad.atom"
	}
	ref := orgListRef(org)
	var projects []store.Project
	var canEdit, canCreate, hasDesign bool
	_ = db.Juntas(ctx,
		func(ctx context.Context) error {
			projects, _ = s.visibleProjectsOfOrg(ctx, up, org.ID)
			ids := make([]uuid.UUID, len(projects))
			for i, p := range projects {
				ids[i] = p.ID
			}
			return db.Juntas(ctx,
				func(ctx context.Context) error {
					cards, _ := s.com.CardsOf(ctx, ids)
					vm.Projects = cardVMsIn(ctx, cards)
					return db.Juntas(ctx,
						func(ctx context.Context) error { s.markHelpWanted(ctx, up, cards, vm.Projects); return nil },
						func(ctx context.Context) error { vm.Releases = s.orgReleases(ctx, cards); return nil })
				},
				func(ctx context.Context) error {
					if langs, err := s.com.LanguagesAmong(ctx, ids); err != nil {
						slog.WarnContext(ctx, "no se pudieron leer los lenguajes de la organización", "org", org.Slug, "error", err)
					} else {
						vm.Languages = langs
					}
					return nil
				})
		},
		func(ctx context.Context) error {
			canEdit = up != nil && s.authz.Can(ctx, authz.ActorOf(*up), authz.OrgSettings, authz.OrgRes(org.ID))
			vm.Intro = s.orgIntro(ctx, up, org, canEdit)
			return nil
		},
		func(ctx context.Context) error { vm.ForMembers = s.orgMemberIntro(ctx, up, org); return nil },
		func(ctx context.Context) error { vm.Listing = s.orgListing(ctx, up, org); return nil },
		func(ctx context.Context) error { vm.Links, _ = s.com.OrgLinks(ctx, org.ID); return nil },
		func(ctx context.Context) error { vm.Contact, _ = s.com.OrgContact(ctx, org.ID); return nil },
		func(ctx context.Context) error {
			vm.Verified, _ = s.com.OrgVerifiedDomain(ctx, org.ID, org.Website)
			return nil
		},
		func(ctx context.Context) error { vm.Image = s.orgImageURL(ctx, org); return nil },
		func(ctx context.Context) error { vm.Discussions = s.orgDiscussions(ctx, org, up); return nil },
		func(ctx context.Context) error {
			if lists, err := s.com.ListsOf(ctx, ref.owner, false); err == nil && len(lists) > 0 {
				vm.Lists = s.listRows(ctx, ref, lists, visibleSet(pub))
			}
			return nil
		},
		func(ctx context.Context) error {
			vm.Collections = s.collectionsOfOrg(ctx, up, "/"+org.Slug)
			return nil
		},
		func(ctx context.Context) error { vm.Sponsor = s.sponsorBoxForOrg(ctx, org); return nil },
		func(ctx context.Context) error {
			if n, err := s.q.CountFollowersOfOrg(ctx, &org.ID); err == nil {
				vm.Followers = int(n)
			}
			return nil
		},
		func(ctx context.Context) error {
			if up == nil {
				return nil
			}
			vm.Follows, _ = s.q.IsFollowingOrg(ctx, store.IsFollowingOrgParams{FollowerID: up.ID, FolloweeOrgID: &org.ID})
			if vm.Follows {
				vm.Announcements, _ = s.com.OrgAnnouncements(ctx, up.ID, org.ID)
			}
			return nil
		},
		func(ctx context.Context) error {
			vm.Members = s.orgPeople(ctx, org)
			vm.HasAgents = vbase.HasAgent(vm.Members)
			if vm.AgentFilter.On {
				vm.Members = dropAgents(vm.Members)
			}
			vm.Members = s.withStatus(ctx, vm.Members)
			return nil
		},
		func(ctx context.Context) error {
			canCreate = up != nil && s.authz.Can(ctx, authz.ActorOf(*up), authz.OrgProjectCreate, authz.OrgRes(org.ID))
			return nil
		},
		func(ctx context.Context) error {
			hasDesign = s.orgHasDesign(ctx, org) && s.orgDesignSeen(ctx, org, up)
			return nil
		},
	)
	vm.AllDiscussions = orgAllDiscussionsHref(org, projects)
	if canEdit {
		vm.ListsHref = ref.base
		vm.SponsorManage = "/orgs/" + org.Slug + "/patrocinio"
		vm.DesignHref = "/orgs/" + org.Slug + "/diseno"
	}
	if canCreate {
		vm.NewProjectHref = "/nuevo?org=" + org.Slug
	}
	if !org.Private {
		desc := strings.TrimSpace(org.Description)
		switch {
		case desc != "":
		case len(pub) == 0:
			desc = textos.ComunidadGentePerfilOrgSinProyectos.T(ctx, org.Name)
		default:
			desc = textos.ComunidadGentePerfilOrgProyectos.T(ctx, org.Name, len(pub))
		}
		vm.Meta = s.metaSite(ctx, up, textos.ComunidadGenteEnJighub.T(ctx, org.Name), desc, "/"+org.Slug, len(pub) == 0)
		if vm.Meta != nil {
			vm.Meta.Image = s.cardURL("/"+org.Slug+"/tarjeta.png", card.Data{Kicker: textos.TarjetaOrganizacion.T(ctx), Title: org.Name,
				Description: org.Description, Footer: org.Slug, Stats: []card.Stat{{Value: strconv.Itoa(len(pub))}}})
			vm.Meta.ImageAlt = textos.ComunidadGentePerfilTarjeta.T(ctx, org.Name)
			if len(pub) > 0 {
				vm.Meta.ImageAlt = textos.ComunidadGentePerfilTarjetaProyectos.T(ctx, org.Name)
			}
		}
	}
	if !vm.Preview && hasDesign {
		if s.wantsDesignAt(w, r, orgDesignCookie, "/") {
			vm.MoreProjects = org.Private || len(vm.Projects) > len(pub)
			s.render(w, r, http.StatusOK, vbase.DesignedOrgPage(vm))
			return
		}
		vm.DesignSee = "/" + org.Slug + "?normal=0"
	}
	vm.Topics = orgTopics(vm.Projects)
	vm.Projects, vm.Search = searchOrgCards(r.Context(), vm.Projects, r.URL.Query())
	s.render(w, r, http.StatusOK, vcomunidad.OrgProfilePage(vm))
}

// visibleProjectsOfOrg es visibleProjects de una sola organización: no carga ni repasa los proyectos de las demás.
func (s *Server) visibleProjectsOfOrg(ctx context.Context, u *store.User, org uuid.UUID) ([]store.Project, error) {
	all, err := s.q.ListProjects(ctx, org)
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, len(all))
	for i, p := range all {
		ids[i] = p.ID
	}
	return s.authz.VisibleAmong(ctx, actorOf(u), ids)
}

// orgPeople son los miembros y los agentes que la página de una organización enseña (community.OrgPeople).
func (s *Server) orgPeople(ctx context.Context, org store.Organization) []vbase.PersonRef {
	people, _ := s.com.OrgPeople(ctx, org.ID, 40)
	var out []vbase.PersonRef
	for _, p := range people {
		ref := personRef(p.Handle, p.Name, p.Kind)
		if p.Role != authz.RoleNone {
			ref.Note = roleText(ctx, p.Role)
		}
		out = append(out, ref)
	}
	return out
}

// roleText es authz.Role.Label en el idioma de quien mira.
func roleText(ctx context.Context, r authz.Role) string {
	switch r {
	case authz.RoleReader:
		return textos.ComunidadGenteRolLector.T(ctx)
	case authz.RoleContributor:
		return textos.ComunidadGenteRolContribuidor.T(ctx)
	case authz.RoleMaintainer:
		return textos.ComunidadGenteRolMantenedor.T(ctx)
	case authz.RoleOwner:
		return textos.ComunidadGenteRolDueno.T(ctx)
	}
	return r.Label()
}

// ---------- bloqueos: Ajustes → Bloqueados ----------

func (s *Server) acctBlocked(w http.ResponseWriter, r *http.Request) {
	s.needUser(func(w http.ResponseWriter, r *http.Request, u store.User) {
		vm := vcomunidad.BlockedVM{Page: s.pageFor(w, r, u, textos.ComunidadGenteBloqueados.T(r.Context()), "ajustes", vbase.Crumb{Label: textos.ComunAjustes.T(r.Context())}, vbase.Crumb{Label: textos.ComunidadGenteBloqueados.T(r.Context())})}
		rows, err := s.q.ListUserBlocks(r.Context(), community.Root(u))
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, textos.ComunidadGenteBloqueadosFallo.T(r.Context()), idioma.Mensaje(r.Context(), err))
			return
		}
		for _, b := range rows {
			vm.Rows = append(vm.Rows, vcomunidad.BlockedRow{ID: b.ID.String(), Handle: b.Handle, Name: b.DisplayName, Kind: b.Kind, At: b.CreatedAt.Time})
		}
		s.render(w, r, http.StatusOK, vcomunidad.BlockedPage(vm))
	})(w, r)
}

func (s *Server) unblockPost(w http.ResponseWriter, r *http.Request, u store.User) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil || !s.formOrFail(w, r) {
		return
	}
	s.finish(w, r, "/ajustes/bloqueados", s.com.UnblockUser(r.Context(), u, id), textos.ComunidadGenteDesbloqueada.T(r.Context()))
}
