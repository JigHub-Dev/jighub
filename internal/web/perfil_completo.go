package web

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/store"
	"jighub/internal/web/ui"
)

// Perfil completo (docs/COMUNIDAD-WEB.md, «Perfil completo»): estado de la cuenta, enlaces propios y listas de proyectos destacados.
// El feed Atom está en perfil_feed.go.

// StatusVM es el estado de una cuenta listo para pintar. Declared rotula la disponibilidad de un agente: la dice él, jig no la comprueba.
type StatusVM struct {
	Message    string
	Avail      string
	AvailLabel string
	Declared   bool
	Until      string // «hasta el 5 ene 2027»; vacío si no vence
}

// Empty dice si no hay nada que mostrar.
func (v StatusVM) Empty() bool { return v.Message == "" && v.AvailLabel == "" }

// PillKind y Icon son el aspecto de la disponibilidad: color e icono van juntos con el texto, nunca solos.
func (v StatusVM) PillKind() string {
	switch v.Avail {
	case community.AvailAvailable:
		return "ok"
	case community.AvailBusy:
		return "aviso"
	}
	return "neutro"
}

func (v StatusVM) Icon() string {
	switch v.Avail {
	case community.AvailAvailable:
		return "circle-check"
	case community.AvailBusy:
		return "circle-dot"
	}
	return "circle-pause"
}

// PillText es el texto de la píldora: «Disponible», o «Disponible (declarada)» si la cuenta es un agente.
func (v StatusVM) PillText() string {
	if v.Declared {
		return v.AvailLabel + " (declarada)"
	}
	return v.AvailLabel
}

func statusVM(st community.Status, agent bool) StatusVM {
	return StatusVM{Message: st.Message, Avail: st.Availability, AvailLabel: community.AvailabilityLabel(st.Availability), Declared: agent && st.Availability != "", Until: st.UntilShort()}
}

// LinkVM es un enlace propio del perfil. Host se muestra junto a la etiqueta para que se vea adónde lleva.
type LinkVM struct {
	Label string
	Href  string
	Host  string
}

func linkVMs(ls []community.Link) []LinkVM {
	out := make([]LinkVM, 0, len(ls))
	for _, l := range ls {
		host := ""
		if u, err := url.Parse(l.URL); err == nil {
			host = u.Hostname()
		}
		out = append(out, LinkVM{Label: l.Label, Href: l.URL, Host: host})
	}
	return out
}

// loadProfileExtras llena el estado, los enlaces, el número de listas y el feed de un perfil que ya se sabe visible para quien mira.
func (s *Server) loadProfileExtras(ctx context.Context, vm *PublicProfileVM, who store.User) {
	vm.Credits = s.profileCredits(ctx, vm.User, who)
	if st, err := s.com.StatusOf(ctx, who.ID); err == nil {
		vm.Status = statusVM(st, vm.IsAgent)
	}
	if ls, err := s.com.LinksOf(ctx, who.ID); err == nil {
		vm.Links = linkVMs(ls)
	}
	if lists, err := s.com.ListsOf(ctx, community.UserOwner(who.ID), vm.CanManage); err == nil && len(lists) > 0 {
		pub, _ := s.visibleProjects(ctx, vm.User)
		vm.Lists = s.listRows(ctx, listRef{owner: community.UserOwner(who.ID), base: "/u/" + who.Handle + "/listas"}, lists, visibleSet(pub))
	}
	if s.canSeeProfile(ctx, nil, who) && s.announceFeeds(ctx) {
		vm.FeedHref = "/u/" + who.Handle + ".atom"
	}
}

// withStatus pone el estado en las tarjetas de persona de una lista (seguidores, miembros, agentes).
func (s *Server) withStatus(ctx context.Context, refs []PersonRef) []PersonRef {
	var handles []string
	for _, r := range refs {
		if r.Kind != "org" {
			handles = append(handles, strings.ToLower(r.Handle))
		}
	}
	if len(handles) == 0 {
		return refs
	}
	got, err := s.com.StatusByHandles(ctx, handles)
	if err != nil || len(got) == 0 {
		return refs
	}
	for i, r := range refs {
		if st, ok := got[strings.ToLower(r.Handle)]; ok && r.Kind != "org" {
			refs[i].Status = statusVM(st, r.Kind == "agent")
		}
	}
	return refs
}

// cardsInOrder son las tarjetas de unos proyectos, en el orden de ids.
func (s *Server) cardsInOrder(ctx context.Context, ids []uuid.UUID) []CardVM {
	if len(ids) == 0 {
		return nil
	}
	cards, _ := s.com.CardsOf(ctx, ids)
	pos := map[uuid.UUID]int{}
	for i, id := range ids {
		pos[id] = i
	}
	sort.SliceStable(cards, func(i, j int) bool { return pos[cards[i].Project.ID] < pos[cards[j].Project.ID] })
	return cardVMs(cards)
}

// ---------- editor: estado y enlaces (se guardan junto con la presentación) ----------

// LinkSlot es un par etiqueta y dirección del editor.
type LinkSlot struct {
	Label string
	URL   string
}

// accountExtrasForm llena lo que el editor de presentación pinta de estado y enlaces.
func (s *Server) accountExtrasForm(ctx context.Context, vm *ProfileEditVM, userID uuid.UUID) {
	vm.Account = true
	if st, err := s.com.StatusOf(ctx, userID); err == nil {
		vm.StatusMsg, vm.StatusAvail, vm.StatusUntil = st.Message, st.Availability, st.ExpiresAt
	}
	if ls, err := s.com.LinksOf(ctx, userID); err == nil {
		for i, l := range ls {
			if i < len(vm.Links) {
				vm.Links[i] = LinkSlot{Label: l.Label, URL: l.URL}
			}
		}
	}
}

// accountExtrasParse valida el estado y los enlaces del formulario sin guardar nada: quien llama guarda todo junto o nada.
func accountExtrasParse(r *http.Request) (community.Status, []community.Link, error) {
	st, err := community.CleanStatus(r.PostFormValue("estado"), r.PostFormValue("disponibilidad"))
	if err != nil {
		return st, nil, err
	}
	until := r.PostFormValue("vence")
	if day := r.PostFormValue("vence_dia"); day != "" { // el día elegido manda sobre la lista
		until = day
	}
	if st.ExpiresAt, err = community.StatusExpiry(until, time.Now()); err != nil {
		return st, nil, err
	}
	links, err := community.CleanLinks(r.PostForm["enlace_etiqueta"], r.PostForm["enlace_url"])
	return st, links, err
}

// ---------- listas de proyectos (de una cuenta o de una organización) ----------

// ListRowVM es una lista en el índice de listas y en el perfil de una organización.
type ListRowVM struct {
	Name        string
	Href        string
	Description string
	N           int // proyectos que quien mira puede ver
	Private     bool
}

// ProfileListsVM es el índice de listas: /u/{handle}/listas y /orgs/{org}/listas.
type ProfileListsVM struct {
	Page
	OwnerName string
	Home      string // el perfil
	Base      string // este índice
	Org       bool
	Manage    bool
	Rows      []ListRowVM
	CanCreate bool
}

// ListItemVM es un proyecto de una lista, con lo necesario para moverlo y quitarlo.
type ListItemVM struct {
	ID    string
	Title string
	Href  string
	First bool // no sube más
	Last  bool // no baja más
}

// ProfileListVM es una lista: /u/{handle}/listas/{slug} y /orgs/{org}/listas/{slug}.
type ProfileListVM struct {
	Page
	OwnerName string
	Home      string
	Base      string // el índice de listas
	Org       bool
	List      community.ProjectList
	Manage    bool
	Cards     []CardVM
	Items     []ListItemVM // solo para quien administra
	Options   []PinOption  // lo que se puede añadir: destacados de la cuenta o proyectos públicos de la organización
	Action    string
	Hidden    int // proyectos de la lista que no se muestran, solo se dice a quien administra
	Available int // cuántos podrían añadirse en total (para explicar un selector vacío)
	AtMax     bool
}

// listRef es de quién son las listas que se miran o se editan.
type listRef struct {
	owner community.Owner
	name  string
	home  string
	base  string
	org   *store.Organization // nil: cuenta
	user  uuid.UUID           // la cuenta, si no es de una organización
}

// listScopeFn resuelve el dueño de las listas de la dirección y si quien mira las administra; listWriteFn exige además que las
// administre. Los dos responden por su cuenta (404 o 403) cuando devuelven ok=false.
type (
	listScopeFn func(w http.ResponseWriter, r *http.Request) (viewer *store.User, ref listRef, manage, ok bool)
	listWriteFn func(w http.ResponseWriter, r *http.Request, u store.User) (ref listRef, ok bool)
)

func (s *Server) registerPerfilCompleto(g *http.ServeMux) {
	for _, v := range []struct {
		prefix string
		scope  listScopeFn
		write  listWriteFn
	}{
		{"/u/{handle}/listas", s.personListScope, s.personListManager},
		{"/orgs/{org}/listas", s.orgListScope, s.orgListManager},
	} {
		g.HandleFunc("GET "+v.prefix, s.listIndex(v.scope))
		g.HandleFunc("GET "+v.prefix+"/{slug}", s.listShow(v.scope))
		g.HandleFunc("POST "+v.prefix, s.needUser(s.listCreate(v.write)))
		g.HandleFunc("POST "+v.prefix+"/{slug}", s.needUser(s.listSave(v.write)))
		g.HandleFunc("POST "+v.prefix+"/{slug}/borrar", s.needUser(s.listDelete(v.write)))
		g.HandleFunc("POST "+v.prefix+"/{slug}/proyectos", s.needUser(s.listItems(v.write)))
	}
}

func personListRef(who store.User) listRef {
	home := "/u/" + who.Handle
	return listRef{owner: community.UserOwner(who.ID), name: who.DisplayName, home: home, base: home + "/listas", user: who.ID}
}

func orgListRef(org store.Organization) listRef {
	return listRef{owner: community.OrgOwner(org.ID), name: org.Name, home: "/" + org.Slug, base: "/orgs/" + org.Slug + "/listas", org: &org}
}

// personListScope: un perfil que no se ve es un 404.
func (s *Server) personListScope(w http.ResponseWriter, r *http.Request) (viewer *store.User, ref listRef, manage, ok bool) {
	ctx := r.Context()
	if v, logged := s.currentUser(r); logged {
		viewer = &v
	}
	who, err := s.userByHandle(ctx, r.PathValue("handle"))
	if err != nil || !s.canSeeProfile(ctx, viewer, who) {
		s.notFound(w, r)
		return nil, listRef{}, false, false
	}
	if viewer != nil {
		_, manage = s.personTarget(ctx, *viewer, who.Handle)
	}
	return viewer, personListRef(who), manage, true
}

// orgShown dice si quien mira ve el perfil de la organización (community.OrgShown, la misma regla que la API).
func (s *Server) orgShown(ctx context.Context, org store.Organization, viewer *store.User) bool {
	shown, err := s.com.OrgShown(ctx, actorOf(viewer), org.ID)
	return err == nil && shown
}

func (s *Server) canEditOrgLists(ctx context.Context, u *store.User, org store.Organization) bool {
	return u != nil && s.authz.Can(ctx, authz.ActorOf(*u), authz.OrgSettings, authz.OrgRes(org.ID))
}

func (s *Server) orgListScope(w http.ResponseWriter, r *http.Request) (viewer *store.User, ref listRef, manage, ok bool) {
	ctx := r.Context()
	if v, logged := s.currentUser(r); logged {
		viewer = &v
	}
	org, err := s.q.GetOrgBySlug(ctx, r.PathValue("org"))
	if err != nil || !s.orgShown(ctx, org, viewer) {
		s.notFound(w, r)
		return nil, listRef{}, false, false
	}
	return viewer, orgListRef(org), s.canEditOrgLists(ctx, viewer, org), true
}

// personListManager: solo la persona dueña (o el responsable de un agente).
func (s *Server) personListManager(w http.ResponseWriter, r *http.Request, u store.User) (listRef, bool) {
	t, can := s.personTarget(r.Context(), u, r.PathValue("handle"))
	if !can {
		s.fail(w, r, http.StatusForbidden, "Eso lo edita quien responde por la cuenta", "Las listas de una persona son suyas; las de un agente, de su responsable.")
		return listRef{}, false
	}
	who, err := s.userByHandle(r.Context(), t.handle)
	if err != nil {
		s.notFound(w, r)
		return listRef{}, false
	}
	return personListRef(who), true
}

// orgListManager: las dueñas de la organización.
func (s *Server) orgListManager(w http.ResponseWriter, r *http.Request, u store.User) (listRef, bool) {
	ctx := r.Context()
	org, err := s.q.GetOrgBySlug(ctx, r.PathValue("org"))
	if err != nil || !s.orgShown(ctx, org, &u) {
		s.notFound(w, r)
		return listRef{}, false
	}
	if !s.canEditOrgLists(ctx, &u, org) {
		s.fail(w, r, http.StatusForbidden, "Eso lo edita quien dirige la organización", "Las listas de una organización las crean y cambian sus dueñas.")
		return listRef{}, false
	}
	return orgListRef(org), true
}

func visibleSet(ps []store.Project) map[uuid.UUID]store.Project {
	m := make(map[uuid.UUID]store.Project, len(ps))
	for _, p := range ps {
		m[p.ID] = p
	}
	return m
}

// listVisible son los proyectos que se muestran en las listas de ese dueño: en una cuenta, los que quien mira puede ver; en una
// organización, sus proyectos públicos (la lista es pública: no depende de quién mire).
func (s *Server) listVisible(ctx context.Context, viewer *store.User, ref listRef) map[uuid.UUID]store.Project {
	if ref.org != nil {
		pub, _ := s.q.ListPublicProjectsOfOrg(ctx, ref.org.ID)
		// Lo retirado, lo que está en duda y lo cerrado al restaurar no sale en la lista.
		pub = slices.DeleteFunc(pub, authz.Hidden)
		return visibleSet(pub)
	}
	projects, _ := s.visibleProjects(ctx, viewer)
	return visibleSet(projects)
}

// listRows arma las filas de un índice, contando solo lo que se muestra.
func (s *Server) listRows(ctx context.Context, ref listRef, lists []community.ProjectList, vis map[uuid.UUID]store.Project) []ListRowVM {
	var rows []ListRowVM
	for _, l := range lists {
		n := 0
		ids, _ := s.com.ListItems(ctx, l.ID)
		for _, id := range ids {
			if _, ok := vis[id]; ok {
				n++
			}
		}
		rows = append(rows, ListRowVM{Name: l.Name, Href: ref.base + "/" + l.Slug, Description: l.Description, N: n, Private: !l.Public})
	}
	return rows
}

func (s *Server) listIndex(scope listScopeFn) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		viewer, ref, manage, ok := scope(w, r)
		if !ok {
			return
		}
		vm := ProfileListsVM{OwnerName: ref.name, Home: ref.home, Base: ref.base, Org: ref.org != nil, Manage: manage}
		vm.Page = s.liteUser(w, r, viewer, "", "Listas de "+ref.name, Crumb{Label: ref.name, Href: ref.home}, Crumb{Label: "Listas"})
		lists, err := s.com.ListsOf(ctx, ref.owner, manage)
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos leer las listas", err.Error())
			return
		}
		vm.Rows = s.listRows(ctx, ref, lists, s.listVisible(ctx, viewer, ref))
		vm.CanCreate = manage && len(lists) < community.MaxProjectLists
		s.render(w, r, http.StatusOK, profileListsPage(vm))
	}
}

func (s *Server) listShow(scope listScopeFn) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		viewer, ref, manage, ok := scope(w, r)
		if !ok {
			return
		}
		l, err := s.com.ListBySlug(ctx, ref.owner, r.PathValue("slug"))
		if err != nil || (!l.Public && !manage) {
			s.notFound(w, r) // una lista privada es un 404 igual al de una que no existe
			return
		}
		vm := ProfileListVM{OwnerName: ref.name, Home: ref.home, Base: ref.base, Org: ref.org != nil, List: l, Manage: manage, Action: ref.base + "/" + l.Slug}
		vm.Page = s.liteUser(w, r, viewer, "", l.Name+" · "+ref.name, Crumb{Label: ref.name, Href: ref.home}, Crumb{Label: "Listas", Href: ref.base}, Crumb{Label: l.Name})
		vis := s.listVisible(ctx, viewer, ref)
		all, err := s.com.ListItems(ctx, l.ID)
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos leer la lista", err.Error())
			return
		}
		var shown []uuid.UUID
		in := map[uuid.UUID]bool{}
		for _, id := range all {
			in[id] = true
			if _, ok := vis[id]; ok {
				shown = append(shown, id)
			}
		}
		vm.Cards = s.cardsInOrder(ctx, shown)
		vm.AtMax = len(all) >= community.MaxListItems
		if manage {
			s.listEditor(ctx, &vm, ref, vis, shown, in)
			vm.Hidden = len(all) - len(shown)
		}
		s.render(w, r, http.StatusOK, profileListPage(vm))
	}
}

// listEditor llena lo que solo ve quien administra: los proyectos para ordenar y quitar, y lo que se puede añadir.
func (s *Server) listEditor(ctx context.Context, vm *ProfileListVM, ref listRef, vis map[uuid.UUID]store.Project, shown []uuid.UUID, in map[uuid.UUID]bool) {
	orgs := map[uuid.UUID]string{}
	orgSlug := func(id uuid.UUID) string {
		slug, ok := orgs[id]
		if !ok {
			if o, err := s.q.GetOrg(ctx, id); err == nil {
				slug = o.Slug
			}
			orgs[id] = slug
		}
		return slug
	}
	title := func(p store.Project) string { return ui.FullName(orgSlug(p.OrgID), p.Slug) }
	for i, id := range shown {
		p := vis[id]
		vm.Items = append(vm.Items, ListItemVM{ID: id.String(), Title: title(p), Href: "/" + orgSlug(p.OrgID) + "/" + p.Slug, First: i == 0, Last: i == len(shown)-1})
	}
	var candidates []uuid.UUID
	if ref.org != nil {
		for id := range vis {
			candidates = append(candidates, id)
		}
	} else {
		candidates, _ = s.com.StarredIDs(ctx, ref.user, 200)
	}
	for _, id := range candidates {
		if p, ok := vis[id]; ok && !in[id] {
			vm.Options = append(vm.Options, PinOption{ID: id.String(), Title: title(p)})
		}
	}
	sort.Slice(vm.Options, func(i, j int) bool { return vm.Options[i].Title < vm.Options[j].Title })
	vm.Available = len(candidates)
}

// auditList deja en la auditoría de la organización los cambios de sus listas; las de una cuenta no se auditan.
func (s *Server) auditList(r *http.Request, u store.User, ref listRef, action string, l community.ProjectList) {
	if ref.org == nil {
		return
	}
	s.audit.Log(r.Context(), audit.Event{OrgID: &ref.org.ID, Action: action, ResourceKind: "project_list", ResourceID: l.ID.String(),
		Detail: map[string]any{"lista": l.Slug}, IP: clientIP(r)}.By(authz.ActorOf(u)))
}

func (s *Server) listCreate(write listWriteFn) func(http.ResponseWriter, *http.Request, store.User) {
	return func(w http.ResponseWriter, r *http.Request, u store.User) {
		if !s.formOrFail(w, r) {
			return
		}
		ref, ok := write(w, r, u)
		if !ok {
			return
		}
		l, err := s.com.CreateList(r.Context(), ref.owner, r.PostFormValue("nombre"), r.PostFormValue("descripcion"), r.PostFormValue("privada") != "on")
		if err != nil {
			s.finish(w, r, ref.base, comErr(err), "")
			return
		}
		s.auditList(r, u, ref, "org.list.create", l)
		msg := "Lista creada. Añade proyectos que ya destacaste."
		if ref.org != nil {
			msg = "Lista creada. Añade proyectos públicos de la organización."
		}
		s.finish(w, r, ref.base+"/"+l.Slug, nil, msg)
	}
}

// listOf carga la lista de una escritura; si no existe, 404.
func (s *Server) listOf(w http.ResponseWriter, r *http.Request, ref listRef) (community.ProjectList, bool) {
	l, err := s.com.ListBySlug(r.Context(), ref.owner, r.PathValue("slug"))
	if err != nil {
		s.notFound(w, r)
		return community.ProjectList{}, false
	}
	return l, true
}

// listForWrite reúne los pasos comunes de una escritura sobre una lista que ya existe.
func (s *Server) listForWrite(w http.ResponseWriter, r *http.Request, u store.User, write listWriteFn) (listRef, community.ProjectList, bool) {
	if !s.formOrFail(w, r) {
		return listRef{}, community.ProjectList{}, false
	}
	ref, ok := write(w, r, u)
	if !ok {
		return listRef{}, community.ProjectList{}, false
	}
	l, ok := s.listOf(w, r, ref)
	return ref, l, ok
}

func (s *Server) listSave(write listWriteFn) func(http.ResponseWriter, *http.Request, store.User) {
	return func(w http.ResponseWriter, r *http.Request, u store.User) {
		ref, l, ok := s.listForWrite(w, r, u, write)
		if !ok {
			return
		}
		err := s.com.UpdateList(r.Context(), l, r.PostFormValue("nombre"), r.PostFormValue("descripcion"), r.PostFormValue("privada") != "on")
		if err == nil {
			s.auditList(r, u, ref, "org.list.update", l)
		}
		s.finish(w, r, ref.base+"/"+l.Slug, comErr(err), "Lista guardada.")
	}
}

func (s *Server) listDelete(write listWriteFn) func(http.ResponseWriter, *http.Request, store.User) {
	return func(w http.ResponseWriter, r *http.Request, u store.User) {
		ref, l, ok := s.listForWrite(w, r, u, write)
		if !ok {
			return
		}
		if err := s.com.DeleteList(r.Context(), l); err != nil {
			s.finish(w, r, ref.base+"/"+l.Slug, err, "")
			return
		}
		s.auditList(r, u, ref, "org.list.delete", l)
		msg := "Lista borrada. Los proyectos siguen destacados."
		if ref.org != nil {
			msg = "Lista borrada. Los proyectos siguen en la organización."
		}
		s.finish(w, r, ref.base, nil, msg)
	}
}

// listItems añade, mueve o quita un proyecto (accion: anadir, subir, bajar o quitar). En una cuenta solo se añade lo que destacó y
// quien administra puede ver; en una organización, sus proyectos públicos.
func (s *Server) listItems(write listWriteFn) func(http.ResponseWriter, *http.Request, store.User) {
	return func(w http.ResponseWriter, r *http.Request, u store.User) {
		ref, l, ok := s.listForWrite(w, r, u, write)
		if !ok {
			return
		}
		ctx := r.Context()
		to := ref.base + "/" + l.Slug
		pid, err := uuid.Parse(strings.TrimSpace(r.PostFormValue("proyecto")))
		if err != nil {
			s.finish(w, r, to, errString("Elige un proyecto de la lista."), "")
			return
		}
		switch r.PostFormValue("accion") {
		case "quitar":
			s.finish(w, r, to, s.com.RemoveFromList(ctx, l, pid), "Quitado de la lista.")
		case "subir", "bajar":
			vis := s.listVisible(ctx, &u, ref)
			err := s.com.MoveInList(ctx, l, pid, r.PostFormValue("accion") == "subir", func(id uuid.UUID) bool { _, ok := vis[id]; return ok })
			s.finish(w, r, to, err, "Orden guardado.")
		default:
			if _, ok := s.listVisible(ctx, &u, ref)[pid]; !ok {
				s.finish(w, r, to, errString("Ese proyecto no existe o no puedes verlo."), "")
				return
			}
			s.finish(w, r, to, comErr(s.com.AddToList(ctx, l, pid)), "Añadido a la lista.")
		}
	}
}
