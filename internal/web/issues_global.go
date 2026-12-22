package web

import (
	"net/http"
	"strconv"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/web/ui"
)

// Issues entre proyectos: `/issues` busca en todos los proyectos que la persona puede leer (authz.VisibleProjects); un anónimo ve
// solo los públicos. Es la misma búsqueda y la misma consulta que la lista de un proyecto (issues.Service.Search), con
// `proyecto:` y `org:` para acotar. Las pestañas son búsquedas ya escritas, con `yo` por quien mira.

// issuesGlobalPerPageProjects limita cuántos proyectos distintos se consultan a jigd para marcar «trabajando» en una página.
const issuesGlobalPerPageProjects = 12

// globalTab es una pestaña de /issues: una búsqueda con nombre.
type globalTab struct {
	Key, Label, Q string
	Login         bool // solo para quien tiene cuenta (usa `yo`)
}

var globalTabs = []globalTab{
	{Key: "asignados", Label: "Asignados a mí", Q: "is:open asignado:yo", Login: true},
	{Key: "abiertos", Label: "Abiertos por mí", Q: "is:open autor:yo", Login: true},
	{Key: "mencionados", Label: "Mencionados", Q: "is:open menciona:yo", Login: true},
	{Key: "todos", Label: "Todos", Q: "is:open"},
}

// GlobalTabVM es una pestaña ya resuelta.
type GlobalTabVM struct {
	Key, Label, Href, Count string
}

// IssueGlobalVM es el dato de `/issues`. Reutiliza IssueListVM para el orden, los estados y la paginación.
type IssueGlobalVM struct {
	IssueListVM
	Tabs      []GlobalTabVM
	Active    string
	Projects  map[uuid.UUID]ProjectRef
	NeedLogin bool // la búsqueda usa `yo` y quien mira no ha entrado
	NoProject bool // no puede leer ningún proyecto
}

// tabKey dice qué pestaña es esta búsqueda sin contar el estado, el orden ni la página (así abiertos y cerrados la mantienen).
func tabKey(q issues.Query) string {
	norm := func(q issues.Query) string {
		q.State, q.Sort, q.Page = "", "", 0
		return q.String()
	}
	for _, t := range globalTabs {
		if norm(issues.ParseQuery(t.Q)) == norm(q) {
			return t.Key
		}
	}
	return ""
}

func (s *Server) issuesGlobal(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	cu, logged := s.currentUser(r)
	var u *store.User
	if logged {
		u = &cu
	}
	_ = s.syncProjects(ctx)
	visible, err := s.authz.VisibleProjects(ctx, actorOf(u))
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer tus proyectos", err.Error())
		return
	}
	orgs, err := s.orgsOf(ctx, visible)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer tus proyectos", err.Error())
		return
	}
	refs := map[uuid.UUID]ProjectRef{}
	cps := make([]conv.Project, 0, len(visible))
	for _, p := range visible {
		org, ok := orgs[p.OrgID]
		if !ok {
			continue
		}
		ref := ProjectRef{Org: org, Project: p}
		refs[p.ID] = ref
		cps = append(cps, convProject(ref))
	}

	qs := r.URL.Query().Get("q")
	if !r.URL.Query().Has("q") {
		qs = "is:open"
		if u != nil {
			qs = "is:open asignado:yo"
		}
	}
	q := issues.ParseQuery(qs)
	q.Page, _ = strconv.Atoi(r.URL.Query().Get("pagina"))
	me := ""
	if u != nil {
		me = u.Handle
	}
	vm := IssueGlobalVM{Projects: refs, Active: tabKey(q)}
	vm.IssueListVM = IssueListVM{Page: s.liteUser(w, r, u, "mis-issues", "Issues", Crumb{Label: "Issues"}), Q: q, QText: q.String(), Base: "/issues"}
	vm.NoProject = len(cps) == 0
	if q.TooBig {
		vm.Page.Flash, vm.Page.FlashKind = issues.ErrFilterTerms.Error(), "error"
	}
	switch {
	case q.UsesMe() && u == nil:
		vm.NeedLogin = true
	case !vm.NoProject:
		if vm.Res, err = s.issues.Search(ctx, cps, q.Resolve(me)); err != nil {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los issues", err.Error())
			return
		}
		vm.OpenTotal, vm.ClosedTot = vm.Res.Open, vm.Res.Closed
		vm.AnyIssue = true
	}
	for _, t := range globalTabs {
		if t.Login && u == nil {
			continue
		}
		tab := GlobalTabVM{Key: t.Key, Label: t.Label, Href: issuesHref("/issues", t.Q)}
		if !vm.NoProject {
			if n, _, err := s.issues.Counts(ctx, cps, issues.ParseQuery(t.Q).Resolve(me)); err == nil && n > 0 {
				tab.Count = strconv.Itoa(n)
			}
		}
		vm.Tabs = append(vm.Tabs, tab)
	}
	if u != nil {
		vm.Working = s.workingAcross(r, refs, vm.Res.Items)
	}
	s.render(w, r, http.StatusOK, issueGlobalView(vm))
}

// workingAcross marca «trabajando» en las filas abiertas: lee las carpetas de cada proyecto de la página (jigd, memorizadas unos segundos).
func (s *Server) workingAcross(r *http.Request, refs map[uuid.UUID]ProjectRef, items []issues.Issue) map[string]bool {
	type folders struct {
		f    jigd.Folders
		slug string
		ok   bool
	}
	seen := map[uuid.UUID]folders{}
	return issues.WorkingSet(func(id uuid.UUID) (jigd.Folders, string, bool) {
		if x, done := seen[id]; done {
			return x.f, x.slug, x.ok
		}
		ref, known := refs[id]
		if !known || len(seen) >= issuesGlobalPerPageProjects {
			return jigd.Folders{}, "", false
		}
		// Las carpetas de un proyecto del que no se es miembro no se leen (misma regla que el enjambre).
		if u, ok := s.currentUser(r); !ok || !s.isMember(r.Context(), ref.Project, &u) {
			seen[id] = folders{slug: ref.Project.Slug}
			return jigd.Folders{}, ref.Project.Slug, false
		}
		x := folders{slug: ref.Project.Slug}
		if st, err := s.loadStatus(r.Context(), ref.Project); err == nil {
			x.f, x.ok = jigd.Folders{Folders: st.Folders}, true
		}
		seen[id] = x
		return x.f, x.slug, x.ok
	}, items)
}

// rowCtx arma la fila de un issue de /issues: su proyecto escrito como org/proyecto y su ruta de issues.
func (vm IssueGlobalVM) rowCtx(i issues.Issue) issueRowCtx {
	ref, ok := vm.Projects[i.ProjectID]
	if !ok {
		return issueRowCtx{Base: "/issues"}
	}
	return issueRowCtx{Base: ref.Base() + "/issues", Project: ui.FullName(ref.Org.Slug, ref.Project.Slug), Working: vm.Working[issues.WorkingKey(i)]}
}

func (vm IssueGlobalVM) tabItems() []ui.TabItem {
	out := make([]ui.TabItem, 0, len(vm.Tabs))
	for _, t := range vm.Tabs {
		out = append(out, ui.TabItem{Key: t.Key, Label: t.Label, Href: t.Href, Count: t.Count})
	}
	return out
}
