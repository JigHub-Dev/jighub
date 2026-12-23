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
	users    map[string]store.User // cuentas de los hechos ya leídas
	nFollow  int                   // cuentas y organizaciones que sigue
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
	sc := activityScope{projects: map[uuid.UUID]store.Project{}, orgs: map[uuid.UUID]store.Organization{}, users: map[string]store.User{}}
	projects, _ := s.visibleProjects(ctx, &u)
	for _, p := range projects {
		sc.projects[p.ID] = p
	}
	fs, err := s.com.FollowScope(ctx, actorOf(&u), u.ID, projects, func(p store.Project) bool { return s.isMember(ctx, p, &u) }, activityWindow)
	if err != nil {
		return sc, err
	}
	sc.in, sc.accounts, sc.nFollow = fs.In, fs.Accounts, fs.Follows
	return sc, nil
}

// ActivityItemVM es un renglón de Actividad.
type ActivityItemVM struct {
	Kind     string // trabajo | proyecto | destacó | estrellas | hecho | anuncio
	Fact     FactVM // lo hecho fuera del código (Kind «hecho»)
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
	Title    string // título del anuncio de una organización seguida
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
	if it.Kind == community.ItemAnnounce {
		v.Title, v.Href = it.Title, base+"/discusiones/"+strconv.Itoa(it.Number)
	}
	if it.Kind == community.ItemFact {
		v.Fact = s.factVM(ctx, sc.users, it.Title, it.ActorID, it.ResponsibleID, it.At)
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
