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
	"jighub/internal/community"
	"jighub/internal/rls"
	"jighub/internal/store"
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
	s.fail(w, r, http.StatusInternalServerError, "No pudimos completar la operación", "Es un fallo nuestro; inténtalo de nuevo.")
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
	vm.Page = s.liteUser(w, r, up, "", who.DisplayName, vbase.Crumb{Label: "Personas", Href: "/buscar?tipo=personas"}, vbase.Crumb{Label: who.Handle})
	if vm.IsAgent {
		vm.Page.Crumbs[0] = vbase.Crumb{Label: "Agentes", Href: "/buscar?tipo=personas"}
	}
	vm.Self = up != nil && up.ID == who.ID
	projects, ids := s.visibleProjects(ctx, up)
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
	s.loadProfileExtras(ctx, &vm, who)
	if n, err := s.q.CountFollowersOfUser(ctx, &who.ID); err == nil {
		vm.Followers = int(n)
	}
	if n, err := s.q.CountFollowingOfUser(ctx, who.ID); err == nil {
		vm.Following = int(n)
	}

	// Cuentas cuyos lands se cuentan: la persona y sus agentes (el responsable responde por todos), o solo el agente.
	var fam []store.User
	if vm.IsAgent {
		fam = []store.User{who}
	} else if fam, err = s.com.Family(ctx, who.ID); err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer ese perfil", err.Error())
		return
	}
	handles := s.com.JigNames(ctx, fam)
	if !vm.IsAgent && !who.DisabledAt.Valid {
		vm.Fragments, _ = s.frags().CountPublic(ctx, who.ID)
	}

	vm.PhotoHash = s.photosNow(ctx)[strings.ToLower(who.Handle)].Hash
	// Diseño propio: en el resumen, salvo que quien mira pida el normal (y eso se recuerda).
	vm.HasDesign = s.designShown(ctx, who)
	designed := vm.HasDesign && s.wantsDesign(w, r)
	vm.Joined = desde(who.CreatedAt.Time)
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
	switch vm.Tab {
	case "proyectos", "destacados":
	case "seguidores", "siguiendo":
		s.profilePeople(ctx, &vm, who)
	default:
		vm.Tab = "resumen"
		vm.Intro = s.accountIntro(ctx, up, who)
		s.profileSummary(ctx, &vm, who, fam, handles, ids, byID)
		if vm.Self {
			vm.CanUploadPhoto = s.cfg.PhotoUpload
			vm.Todo = profileTodo(&vm)
		}
	}
	vm.Logros = s.logrosOf(ctx, who, fam, projects, ids)
	// «Cuenta desde» repite «Se unió en», que ya está arriba.
	vm.Logros = slices.DeleteFunc(vm.Logros, func(l vbase.LogroVM) bool { return l.Key == "cuenta-desde" })
	if vm.AgentFilter.On && (vm.Tab == "seguidores" || vm.Tab == "siguiendo") {
		vm.People = dropAgents(vm.People)
	}
	vm.People, vm.Agents = s.withStatus(ctx, vm.People), s.withStatus(ctx, vm.Agents)
	if vm.Tab == "resumen" {
		desc := strings.TrimSpace(who.Bio)
		if desc == "" {
			desc = who.DisplayName + " en jighub: " + vbase.CountLabel(vm.Stats.Kept, "land sigue", "lands siguen") + " en el tronco, en " + vbase.CountLabel(vm.ProjectsN, "proyecto público", "proyectos públicos") + "."
			if vm.HasGreen {
				desc += " " + strconv.Itoa(vm.GreenPct) + " % en verde."
			}
		}
		vm.Meta = s.metaProfile(up, who, desc, vm.Stats.Kept)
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
				ref.Note = "perfil privado"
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
var propTask = regexp.MustCompile(`^Propuesta #([0-9]+), versión [0-9]+$`)

// workHref lleva a lo que se ve: un land de una propuesta vive en su rama y no tiene página de cambio.
func workHref(base, task string, tx int64) string {
	if m := propTask.FindStringSubmatch(task); m != nil {
		return base + "/propuestas/" + m[1]
	}
	return base + "/cambio/" + strconv.FormatInt(tx, 10)
}

// starPageSize son los destacados por página del perfil; starScanMax, los que se miran de una cuenta.
const (
	starPageSize = 30
	starScanMax  = 1000
)

// profileStars pone en el perfil los destacados que quien mira puede ver: StarsCount los cuenta todos y Starred trae la
// página pedida de los que casan con StarText.
func (s *Server) profileStars(ctx context.Context, vm *vbase.PublicProfileVM, who store.User, visible []uuid.UUID, page int) {
	starred, _ := s.q.ListStarredProjectIDs(ctx, store.ListStarredProjectIDsParams{UserID: who.ID, Limit: starScanMax})
	ok := map[uuid.UUID]bool{}
	for _, id := range visible {
		ok[id] = true
	}
	var ids []uuid.UUID
	for _, id := range starred {
		if ok[id] {
			ids = append(ids, id)
		}
	}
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
	return &vbase.ResponsibleVM{Name: "responsable desconocido", Kind: "person"}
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
	msg := "Sigues a " + who.Handle + ": lo que haga aparece en Actividad y en un resumen semanal, no en un aviso por land."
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
		s.finish(w, r, to, s.com.SetOrgAnnouncements(ctx, u.ID, org.ID, false), "Ya no te avisamos de sus anuncios.")
		return
	case "anuncios":
		err := comErr(s.com.FollowOrg(ctx, u, org.ID))
		if err == nil {
			err = s.com.SetOrgAnnouncements(ctx, u.ID, org.ID, true)
		}
		s.finish(w, r, to, err, "Te avisaremos de los anuncios de "+org.Name+" en Para mirar y por correo.")
		return
	}
	s.finish(w, r, to, comErr(s.com.FollowOrg(ctx, u, org.ID)), "Sigues a "+org.Name+": lo que haga aparece en Actividad y en un resumen semanal.")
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
		s.finish(w, r, to, errString("Los bloqueos los hace una persona."), "")
		return
	}
	if quitar {
		s.finish(w, r, to, s.com.UnblockUser(ctx, u, community.Root(who)), who.Handle+" ya no está bloqueada.")
		return
	}
	s.finish(w, r, to, comErr(s.com.BlockUser(ctx, u, who)), "Bloqueaste a "+who.Handle+" y a todo lo que responde por ella: no puede seguirte, y dejaron de seguirse.")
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
			s.fail(w, r, http.StatusForbidden, "Eso lo decide quien responde por el agente", "El perfil de un agente lo activa su responsable.")
			return
		}
		public = r.PostFormValue("publico") == "on"
		model = formVal(r, "modelo")
		if public && !who.AgentPublic && s.orgBound(ctx, who) {
			s.finish(w, r, to, errString("Este agente responde por una organización privada: no puede tener perfil público. Para participar fuera, usa «Crear un agente público» con un responsable público."), "")
			return
		}
		if len([]rune(model)) > 80 {
			s.finish(w, r, to, errString("El modelo declarado es un nombre corto (hasta 80 caracteres)."), "")
			return
		}
	} else {
		if who.ID != u.ID {
			s.fail(w, r, http.StatusForbidden, "Es el perfil de otra persona", "Cada quien decide el suyo.")
			return
		}
		hidden = r.PostFormValue("oculto") == "on"
	}
	err = s.q.SetUserProfileFlags(ctx, store.SetUserProfileFlagsParams{ID: who.ID, ProfileHidden: hidden, AgentPublic: public, DeclaredModel: model})
	s.finish(w, r, to, err, "Perfil actualizado.")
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
	if owner, err := s.q.GetPersonalSpaceOwner(rls.Maintenance(ctx, "página de un espacio personal: de quién es"), org.ID); err == nil {
		if who, err := s.q.GetUser(ctx, owner); err == nil && s.canSeeProfile(ctx, up, who) {
			http.Redirect(w, r, "/u/"+who.Handle, http.StatusFound)
			return
		}
	}
	vm := vbase.OrgProfileVM{Org: org, LoggedIn: logged, AgentFilter: agentFilterOf(r)}
	if up != nil {
		if _, err := s.q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: org.ID, UserID: up.ID}); err == nil {
			vm.IsMember = true
		}
	}
	// «Como lo ve alguien de fuera» solo quita: el contenido se arma sin cuenta y la cabecera sigue siendo la de quien mira.
	seen := up
	if vm.IsMember && s.orgShown(ctx, org, nil) {
		vm.PreviewHref = "/" + org.Slug + "?como=publico"
		if r.URL.Query().Get("como") == "publico" {
			vm.Preview, vm.IsMember, up = true, false, nil
		}
	}
	projects, _ := s.visibleProjects(ctx, up)
	var ids []uuid.UUID
	for _, p := range projects {
		if p.OrgID == org.ID {
			ids = append(ids, p.ID)
		}
	}
	pub, _ := s.q.ListPublicProjectsOfOrg(ctx, org.ID)
	// Ni en la cuenta que se comparte ni en las listas: lo retirado, lo que está en duda y lo cerrado al restaurar.
	pub = slices.DeleteFunc(pub, authz.Hidden)
	if !s.orgShown(ctx, org, up) { // la misma regla que seguirla, sus listas y sus tableros (internal/community/visibilidad.go)
		s.notFound(w, r)
		return
	}
	vm.Page = s.liteUser(w, r, seen, "", org.Name, vbase.Crumb{Label: "Organizaciones"}, vbase.Crumb{Label: org.Name})
	if s.orgShown(ctx, org, nil) && s.announceFeeds(ctx) {
		vm.FeedHref = "/orgs/" + org.Slug + "/actividad.atom"
	}
	cards, _ := s.com.CardsOf(ctx, ids)
	vm.Projects = cardVMs(cards)
	s.markHelpWanted(ctx, up, cards, vm.Projects)
	vm.Releases = s.orgReleases(ctx, cards)
	if langs, err := s.com.LanguagesAmong(ctx, ids); err != nil {
		slog.WarnContext(ctx, "no se pudieron leer los lenguajes de la organización", "org", org.Slug, "error", err)
	} else {
		vm.Languages = langs
	}
	canEdit := up != nil && s.authz.Can(ctx, authz.ActorOf(*up), authz.OrgSettings, authz.OrgRes(org.ID))
	vm.Intro = s.orgIntro(ctx, up, org, canEdit)
	vm.ForMembers = s.orgMemberIntro(ctx, up, org)
	vm.Listing = s.orgListing(ctx, up, org)
	vm.Links, _ = s.com.OrgLinks(ctx, org.ID)
	vm.Contact, _ = s.com.OrgContact(ctx, org.ID)
	vm.Verified, _ = s.com.OrgVerifiedDomain(ctx, org.ID, org.Website)
	vm.Image = s.orgImageURL(ctx, org)
	vm.Discussions = s.orgDiscussions(ctx, org, up)
	vm.AllDiscussions = orgAllDiscussionsHref(org, projects)
	ref := orgListRef(org)
	if lists, err := s.com.ListsOf(ctx, ref.owner, false); err == nil && len(lists) > 0 {
		vm.Lists = s.listRows(ctx, ref, lists, visibleSet(pub))
	}
	if canEdit {
		vm.ListsHref = ref.base
	}
	for _, c := range s.visibleCollections(ctx, up) {
		if c.OwnerHref == "/"+org.Slug {
			vm.Collections = append(vm.Collections, c)
		}
	}
	vm.Sponsor = s.sponsorBoxForOrg(ctx, org)
	if canEdit {
		vm.SponsorManage = "/orgs/" + org.Slug + "/patrocinio"
	}
	if n, err := s.q.CountFollowersOfOrg(ctx, &org.ID); err == nil {
		vm.Followers = int(n)
	}
	if up != nil {
		vm.Follows, _ = s.q.IsFollowingOrg(ctx, store.IsFollowingOrgParams{FollowerID: up.ID, FolloweeOrgID: &org.ID})
		if vm.Follows {
			vm.Announcements, _ = s.com.OrgAnnouncements(ctx, up.ID, org.ID)
		}
	}
	vm.Members = s.orgPeople(ctx, org)
	vm.HasAgents = vbase.HasAgent(vm.Members)
	listed := false
	for _, p := range pub {
		listed = listed || p.Listed
	}
	if up != nil && s.authz.Can(ctx, authz.ActorOf(*up), authz.OrgProjectCreate, authz.OrgRes(org.ID)) {
		vm.NewProjectHref = "/nuevo?org=" + org.Slug
	}
	if !org.Private {
		desc := strings.TrimSpace(org.Description)
		switch {
		case desc != "":
		case len(pub) == 0:
			desc = org.Name + " en jighub. Todavía no tiene proyectos públicos."
		default:
			desc = "Proyectos públicos de " + org.Name + " en jighub: " + strconv.Itoa(len(pub)) + ", con el estado de su tronco."
		}
		vm.Meta = s.metaSite(up, org.Name+" en jighub", desc, "/"+org.Slug, !listed)
		if vm.Meta != nil {
			vm.Meta.Image = s.abs("/" + org.Slug + "/tarjeta.png")
			vm.Meta.ImageAlt = "Tarjeta de " + org.Name + " en jighub"
			if len(pub) > 0 {
				vm.Meta.ImageAlt = "Tarjeta de " + org.Name + ": sus proyectos públicos y el estado de sus troncos"
			}
		}
	}
	if vm.AgentFilter.On {
		vm.Members = dropAgents(vm.Members)
	}
	vm.Members = s.withStatus(ctx, vm.Members)
	if canEdit {
		vm.DesignHref = "/orgs/" + org.Slug + "/diseno"
	}
	if !vm.Preview && s.orgHasDesign(ctx, org) && s.orgDesignSeen(ctx, org, up) {
		if s.wantsDesignAt(w, r, orgDesignCookie, "/") {
			vm.MoreProjects = org.Private || len(vm.Projects) > len(pub)
			s.render(w, r, http.StatusOK, vbase.DesignedOrgPage(vm))
			return
		}
		vm.DesignSee = "/" + org.Slug + "?normal=0"
	}
	vm.Topics = orgTopics(vm.Projects)
	vm.Projects, vm.Search = searchOrgCards(vm.Projects, r.URL.Query())
	s.render(w, r, http.StatusOK, vcomunidad.OrgProfilePage(vm))
}

// orgPeople son los miembros y los agentes que la página de una organización enseña (community.OrgPeople).
func (s *Server) orgPeople(ctx context.Context, org store.Organization) []vbase.PersonRef {
	people, _ := s.com.OrgPeople(ctx, org.ID, 40)
	var out []vbase.PersonRef
	for _, p := range people {
		ref := personRef(p.Handle, p.Name, p.Kind)
		if p.Role != authz.RoleNone {
			ref.Note = p.Role.Label()
		}
		out = append(out, ref)
	}
	return out
}

// ---------- bloqueos: Ajustes → Bloqueados ----------

func (s *Server) acctBlocked(w http.ResponseWriter, r *http.Request) {
	s.needUser(func(w http.ResponseWriter, r *http.Request, u store.User) {
		vm := vcomunidad.BlockedVM{Page: s.pageFor(w, r, u, "Bloqueados", "ajustes", vbase.Crumb{Label: "Ajustes"}, vbase.Crumb{Label: "Bloqueados"})}
		rows, err := s.q.ListUserBlocks(r.Context(), community.Root(u))
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos leer tus bloqueos", err.Error())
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
	s.finish(w, r, "/ajustes/bloqueados", s.com.UnblockUser(r.Context(), u, id), "Desbloqueada.")
}
