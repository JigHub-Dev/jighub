package web

import (
	"context"
	"net/http"
	"net/url"
	"strconv"

	"github.com/a-h/templ"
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
//
// La lista se pinta por tandas y sin contar nada; los recuentos (abiertos, cerrados y los de las pestañas) recorren todo lo que
// cumple cada búsqueda, así que la página los pide después a la misma dirección con `solo=cuentas`.

// issuesGlobalPerPageProjects limita cuántos proyectos distintos se consultan a jigd para marcar «trabajando» en una página.
const issuesGlobalPerPageProjects = 12

// issuesGlobalMaxPage acota el número de página que llega en la dirección antes de convertirlo en un salto.
const issuesGlobalMaxPage = 100_000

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
	NeedLogin bool          // la búsqueda usa `yo` y quien mira no ha entrado
	NoProject bool          // no puede leer ningún proyecto
	Views     []issues.View // sus búsquedas guardadas (vistas_globales.go)
	More      bool          // hay otra tanda detrás de esta
	CountsURL string        // de dónde pide la página los recuentos; vacía si ya vienen puestos
}

// globalTabList son las pestañas de quien mira, todavía sin número.
func globalTabList(u *store.User) []GlobalTabVM {
	out := make([]GlobalTabVM, 0, len(globalTabs))
	for _, t := range globalTabs {
		if !t.Login || u != nil {
			out = append(out, GlobalTabVM{Key: t.Key, Label: t.Label, Href: issuesHref("/issues", t.Q)})
		}
	}
	return out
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
	r = s.withMember(r, u) // `cola:` en la búsqueda
	ctx = r.Context()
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
	if r.URL.Query().Get("solo") == "cuentas" {
		s.issuesGlobalCounts(w, r, u, cps, q)
		return
	}
	vm := IssueGlobalVM{Projects: refs, Active: tabKey(q), Tabs: globalTabList(u)}
	vm.IssueListVM = IssueListVM{Page: s.liteUser(w, r, u, "mis-issues", "Issues", Crumb{Label: "Issues"}), Q: q, QText: q.String(), Base: "/issues"}
	vm.NoProject = len(cps) == 0
	if q.TooBig {
		vm.Page.Flash, vm.Page.FlashKind = issues.ErrFilterTerms.Error(), "error"
	}
	switch {
	case q.UsesMe() && u == nil:
		vm.NeedLogin = true
	case !vm.NoProject:
		if vm.Res, vm.More, err = s.issuesGlobalBatch(ctx, cps, q.Resolve(me)); err != nil {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los issues", err.Error())
			return
		}
		vm.AnyIssue = true
	}
	if !vm.NoProject {
		vm.CountsURL = "/issues?" + url.Values{"q": {qs}, "solo": {"cuentas"}}.Encode()
	}
	if u != nil {
		vm.Working = s.workingAcross(r, refs, vm.Res.Items)
		if vm.Views, err = s.issues.Views(ctx, u.ID); err != nil {
			s.logErr(r, err) // la página sirve sin ellas
		}
	}
	lists := s.listRefs(ctx)
	vm.Refs = map[uuid.UUID]templ.Component{}
	for _, i := range vm.Res.Items {
		if ref, ok := vm.Projects[i.ProjectID]; ok {
			vm.Refs[i.ID] = lists.beside(ref.Project, i.Title)
		}
	}
	if kind, text := s.takeFlash(w, r); text != "" && !q.TooBig {
		vm.Page.Flash, vm.Page.FlashKind = text, kind
	}
	s.render(w, r, http.StatusOK, issueGlobalView(vm))
}

// issuesGlobalBatch lee la tanda pedida sin contar: pide una fila de más, que dice si hay otra.
func (s *Server) issuesGlobalBatch(ctx context.Context, cps []conv.Project, q issues.Query) (issues.Result, bool, error) {
	q.Page = min(max(q.Page, 1), issuesGlobalMaxPage)
	items, err := s.issues.SearchRows(ctx, cps, q, (q.Page-1)*issues.PerPage, issues.PerPage+1)
	if err != nil {
		return issues.Result{}, false, err
	}
	if len(items) == 0 && q.Page > 1 {
		// Más allá de la última (se cerraron en lote los que quedaban, o la dirección está escrita a mano): solo aquí se cuenta,
		// para ir a la última.
		res, err := s.issues.Search(ctx, cps, q)
		return res, res.Page < res.Pages, err
	}
	more := len(items) > issues.PerPage
	if more {
		items = items[:issues.PerPage]
	}
	return issues.Result{Items: items, Page: q.Page}, more, nil
}

// issuesGlobalCounts son los recuentos de /issues, para la página ya pintada. Van por los mismos proyectos que la lista (`cps`,
// lo que quien mira puede leer): no cuentan nada que no pudiera ver en ella.
func (s *Server) issuesGlobalCounts(w http.ResponseWriter, r *http.Request, u *store.User, cps []conv.Project, q issues.Query) {
	ctx := r.Context()
	me := ""
	if u != nil {
		me = u.Handle
	}
	vm := IssueGlobalVM{Active: tabKey(q), Tabs: globalTabList(u)}
	vm.IssueListVM = IssueListVM{Q: q, QText: q.String(), Base: "/issues"}
	counted := len(cps) > 0 && !(q.UsesMe() && u == nil)
	if counted {
		var err error
		if vm.Res.Open, vm.Res.Closed, err = s.issues.Counts(ctx, cps, q.Resolve(me)); err != nil {
			s.logErr(r, err)
			http.Error(w, "No pudimos contar los issues", http.StatusInternalServerError)
			return
		}
	}
	for i := range vm.Tabs {
		if len(cps) == 0 {
			break
		}
		tab := &vm.Tabs[i]
		// La pestaña en la que se está es la misma búsqueda sin contar el estado: no se cuenta dos veces.
		n := vm.Res.Open
		if tab.Key != vm.Active || !counted {
			for _, t := range globalTabs {
				if t.Key != tab.Key {
					continue
				}
				var err error
				if n, _, err = s.issues.Counts(ctx, cps, issues.ParseQuery(t.Q).Resolve(me)); err != nil {
					s.logErr(r, err) // la pestaña queda sin número
					n = 0
				}
			}
		}
		if n > 0 {
			tab.Count = strconv.Itoa(n)
		}
	}
	s.render(w, r, http.StatusOK, issueGlobalCounts(vm))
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
	return issueRowCtx{Base: ref.Base() + "/issues", Project: ui.FullName(ref.Org.Slug, ref.Project.Slug), Working: vm.Working[issues.WorkingKey(i)], Refs: vm.Refs[i.ID]}
}

func (vm IssueGlobalVM) tabItems() []ui.TabItem {
	out := make([]ui.TabItem, 0, len(vm.Tabs))
	for _, t := range vm.Tabs {
		out = append(out, ui.TabItem{Key: t.Key, Label: t.Label, Href: t.Href, Count: t.Count})
	}
	return out
}
