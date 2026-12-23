package web

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"jighub/internal/community"
	"jighub/internal/store"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcomunidad"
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

func (s *Server) activity(w http.ResponseWriter, r *http.Request, u store.User) {
	ctx := r.Context()
	q := r.URL.Query()
	vm := vcomunidad.ActivityVM{Page: s.pageFor(w, r, u, "Actividad", "actividad", vbase.Crumb{Label: "Actividad"}), Window: activityWindow}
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
	if community.ActivityType(q.Get("que")) {
		vm.Only = q.Get("que")
	}
	for _, a := range sc.accounts {
		if a.Handle == q.Get("quien") {
			vm.Who = a.Handle
		}
	}
	vm.NFollow, vm.NWatch = sc.nFollow, len(sc.in.Watched)
	vm.Filtered = vm.Who != "" || vm.Kind != "" || vm.Only != ""
	for _, a := range sc.accounts {
		vm.Accounts = append(vm.Accounts, vcomunidad.ActivityAccountVM{Handle: a.Handle, Label: a.Name + " (@" + a.Handle + ")", Chosen: a.Handle == vm.Who})
	}

	in := sc.in
	in.Source, in.Who, in.Kind, in.Only, in.Limit = vm.Source, vm.Who, vm.Kind, vm.Only, activityPage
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
		vm.Next = vcomunidad.ActivityHref(vm, strconv.FormatInt(next.UnixMilli(), 10))
	}
	if paged {
		vm.First = vcomunidad.ActivityHref(vm, "")
	}
	s.render(w, r, http.StatusOK, vcomunidad.ActivityPageT(vm))
}

func (s *Server) activityItemVM(ctx context.Context, sc *activityScope, it community.FeedItem) vcomunidad.ActivityItemVM {
	p := sc.projects[it.ProjectID]
	o := s.orgName(ctx, sc, p.OrgID)
	base := "/" + o.Slug + "/" + p.Slug
	v := vcomunidad.ActivityItemVM{Kind: it.Kind, Project: ui.FullName(o.Slug, p.Slug), Href: base, At: it.At, Via: it.Via, Stars: it.Stars, Who: it.Who, WhoName: it.Name, Desc: p.Description, Topic: it.Topic}
	if it.Kind == community.ItemWork {
		v.Task, v.Motive, v.Lands, v.Kept, v.Reverted, v.Agents = it.Task, it.Motive, it.Lands, it.Kept, it.Reverted, it.Agents
		v.TxHref = base + "/cambio/" + strconv.FormatInt(it.LastTx, 10)
	}
	if it.Kind == community.ItemAnnounce {
		v.Title, v.Href = it.Title, base+"/discusiones/"+strconv.Itoa(it.Number)
	}
	if it.Kind == community.ItemRelease {
		v.Title, v.Tag, v.Pre, v.Href = it.Title, it.Tag, it.Prerelease, base
	}
	if it.Kind == community.ItemFact {
		v.Fact = s.factVM(ctx, sc.users, it.Title, it.ActorID, it.ResponsibleID, it.At)
	}
	return v
}
