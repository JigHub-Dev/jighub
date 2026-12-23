package web

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/google/uuid"

	"jighub/internal/community"
	"jighub/internal/store"
	"jighub/internal/web/ui"
)

// Actividad (/actividad): lo que hicieron las cuentas y organizaciones que sigues y los proyectos que observas, agrupado por
// tarea. Solo lo que quien mira puede ver. Es la misma fuente del resumen semanal (seguidos.go). Una estrella nueva o un
// seguidor nuevo nunca avisan: aquí son una cuenta o una línea, no una notificación.

const (
	activityPage   = 25 // renglones por página
	activityWindow = 60 // días hacia atrás
)

// activityScope es lo que quien mira sigue y puede ver, ya resuelto.
type activityScope struct {
	in       community.FeedInput
	accounts []community.FeedAccount
	projects map[uuid.UUID]store.Project
	orgs     map[uuid.UUID]store.Organization
	nFollow  int // cuentas y organizaciones que sigue
}

func (s *Server) orgName(ctx context.Context, sc *activityScope, id uuid.UUID) store.Organization {
	o, ok := sc.orgs[id]
	if !ok {
		o, _ = s.q.GetOrg(ctx, id)
		sc.orgs[id] = o
	}
	return o
}

// activityScopeOf resuelve a quién sigue, qué observa y qué puede ver una persona.
func (s *Server) activityScopeOf(ctx context.Context, u store.User) (activityScope, error) {
	sc := activityScope{projects: map[uuid.UUID]store.Project{}, orgs: map[uuid.UUID]store.Organization{}}
	projects, ids := s.visibleProjects(ctx, &u)
	for _, p := range projects {
		sc.projects[p.ID] = p
	}
	sc.in = community.FeedInput{Viewer: u.ID, Visible: ids, Days: activityWindow}

	users, err := s.q.ListFollowedUsers(ctx, store.ListFollowedUsersParams{FollowerID: u.ID, Limit: 200})
	if err != nil {
		return sc, err
	}
	for _, f := range users {
		who, err := s.q.GetUser(ctx, f.ID)
		if err != nil || !s.canSeeProfile(ctx, &u, who) {
			continue // un perfil que ya no se puede ver no deja ver su actividad
		}
		fam := []store.User{who}
		if who.Kind != "agent" {
			if fam, err = s.com.Family(ctx, who.ID); err != nil {
				return sc, err
			}
		}
		sc.accounts = append(sc.accounts, community.FeedAccount{UserID: who.ID, Handle: who.Handle, Name: who.DisplayName, Kind: who.Kind, Handles: s.com.JigNames(ctx, fam)})
	}
	sc.in.Accounts = sc.accounts
	orgs, err := s.q.ListFollowedOrgs(ctx, store.ListFollowedOrgsParams{FollowerID: u.ID, Limit: 200})
	if err != nil {
		return sc, err
	}
	followedOrg := map[uuid.UUID]bool{}
	for _, o := range orgs {
		followedOrg[o.ID] = true
		sc.in.OrgIDs = append(sc.in.OrgIDs, o.ID)
	}
	for _, p := range projects {
		if followedOrg[p.OrgID] {
			sc.in.OrgProjects = append(sc.in.OrgProjects, p.ID)
		}
	}
	topics, err := s.com.FollowedTopics(ctx, u.ID)
	if err != nil {
		return sc, err
	}
	sc.nFollow = len(sc.accounts) + len(orgs) + len(topics)

	watched, err := s.q.ListWatchedProjectIDs(ctx, u.ID)
	if err != nil {
		return sc, err
	}
	for _, id := range watched {
		if _, ok := sc.projects[id]; ok {
			sc.in.Watched = append(sc.in.Watched, id)
		}
	}
	return sc, nil
}

// ActivityItemVM es un renglón de Actividad.
type ActivityItemVM struct {
	Kind     string // trabajo | proyecto | destacó | estrellas
	Project  string
	Href     string
	Task     string
	Motive   string
	Lands    int
	Kept     int
	Reverted int
	Agents   []string
	At       time.Time
	TxHref   string
	Via      string // «seguidos», «observados» o «ambos»
	Stars    int
	Who      string
	WhoName  string
	Desc     string
	Topic    string // proyecto nuevo de un tema seguido
}

// ActivityAccountVM es una cuenta seguida, para el filtro.
type ActivityAccountVM struct {
	Handle string
	Label  string
	Chosen bool
}

// ActivityVM es el dato de la página Actividad.
type ActivityVM struct {
	Page
	Source   string // "" | seguidos | observados
	Who      string
	Kind     string
	Accounts []ActivityAccountVM
	Items    []ActivityItemVM
	Next     string // enlace a «Más antiguas»
	First    string // enlace a «Lo más reciente» (en páginas posteriores)
	NFollow  int
	NWatch   int
	Filtered bool
	Window   int
}

func (s *Server) activity(w http.ResponseWriter, r *http.Request, u store.User) {
	ctx := r.Context()
	q := r.URL.Query()
	vm := ActivityVM{Page: s.pageFor(w, r, u, "Actividad", "actividad", Crumb{Label: "Actividad"}), Window: activityWindow}
	switch q.Get("fuente") {
	case community.FeedFollowed, community.FeedWatched:
		vm.Source = q.Get("fuente")
	}
	switch q.Get("tipo") {
	case community.AuthorPerson, community.AuthorAgent:
		vm.Kind = q.Get("tipo")
	}
	sc, err := s.activityScopeOf(ctx, u)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer tu actividad", err.Error())
		return
	}
	for _, a := range sc.accounts {
		if a.Handle == q.Get("quien") {
			vm.Who = a.Handle
		}
	}
	vm.NFollow, vm.NWatch = sc.nFollow, len(sc.in.Watched)
	vm.Filtered = vm.Who != "" || vm.Kind != ""
	for _, a := range sc.accounts {
		vm.Accounts = append(vm.Accounts, ActivityAccountVM{Handle: a.Handle, Label: a.Name + " (@" + a.Handle + ")", Chosen: a.Handle == vm.Who})
	}

	in := sc.in
	in.Source, in.Who, in.Kind, in.Limit = vm.Source, vm.Who, vm.Kind, activityPage
	paged := false
	if ms, err := strconv.ParseInt(q.Get("antes"), 10, 64); err == nil && ms > 0 {
		in.Before, paged = time.UnixMilli(ms), true
	}
	items, next, err := s.com.Feed(ctx, in)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer tu actividad", err.Error())
		return
	}
	for _, it := range items {
		vm.Items = append(vm.Items, s.activityItemVM(ctx, &sc, it))
	}
	motives := make([]motiveIn, len(items))
	for i, it := range items {
		motives[i] = motiveIn{it.ProjectID, &vm.Items[i].Motive}
	}
	s.titleMotivesIn(ctx, motives)
	if !next.IsZero() {
		vm.Next = activityHref(vm, strconv.FormatInt(next.UnixMilli(), 10))
	}
	if paged {
		vm.First = activityHref(vm, "")
	}
	s.render(w, r, http.StatusOK, activityPageT(vm))
}

func (s *Server) activityItemVM(ctx context.Context, sc *activityScope, it community.FeedItem) ActivityItemVM {
	p := sc.projects[it.ProjectID]
	o := s.orgName(ctx, sc, p.OrgID)
	base := "/" + o.Slug + "/" + p.Slug
	v := ActivityItemVM{Kind: it.Kind, Project: ui.FullName(o.Slug, p.Slug), Href: base, At: it.At, Via: it.Via, Stars: it.Stars, Who: it.Who, WhoName: it.Name, Desc: p.Description, Topic: it.Topic}
	if it.Kind == community.ItemWork {
		v.Task, v.Motive, v.Lands, v.Kept, v.Reverted, v.Agents = it.Task, it.Motive, it.Lands, it.Kept, it.Reverted, it.Agents
		v.TxHref = base + "/cambio/" + strconv.FormatInt(it.LastTx, 10)
	}
	return v
}

// activityHref arma un enlace de Actividad con los filtros de la página y, si lo hay, el punto desde el que seguir.
func activityHref(vm ActivityVM, before string) string {
	q := url.Values{}
	if vm.Source != "" {
		q.Set("fuente", vm.Source)
	}
	if vm.Who != "" {
		q.Set("quien", vm.Who)
	}
	if vm.Kind != "" {
		q.Set("tipo", vm.Kind)
	}
	if before != "" {
		q.Set("antes", before)
	}
	if len(q) == 0 {
		return "/actividad"
	}
	return "/actividad?" + q.Encode()
}
