package web

import (
	"context"
	"net/http"
	"net/url"
	"strconv"

	"github.com/a-h/templ"
	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vtrabajo"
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
	Key   string
	Label idioma.Texto
	Q     string
	Login bool // solo para quien tiene cuenta (usa `yo`)
}

var globalTabs = []globalTab{
	{Key: "asignados", Label: textos.IssuesNTabAsignados, Q: "is:open asignado:yo", Login: true},
	{Key: "abiertos", Label: textos.IssuesNTabAbiertos, Q: "is:open autor:yo", Login: true},
	{Key: "mencionados", Label: textos.IssuesNTabMencionados, Q: "is:open menciona:yo", Login: true},
	{Key: "todos", Label: textos.IssuesNTabTodos, Q: "is:open"},
}

// globalTabList son las pestañas de quien mira, todavía sin número.
func globalTabList(ctx context.Context, u *store.User) []vbase.GlobalTabVM {
	out := make([]vbase.GlobalTabVM, 0, len(globalTabs))
	for _, t := range globalTabs {
		if !t.Login || u != nil {
			out = append(out, vbase.GlobalTabVM{Key: t.Key, Label: t.Label.T(ctx), Href: vbase.IssuesHref("/issues", t.Q)})
		}
	}
	return out
}

// tabKey dice qué pestaña es esta búsqueda sin contar el estado, el orden ni la página (así abiertos y cerrados la mantienen).
func tabKey(q issues.Query) string {
	norm := func(q issues.Query) string {
		q.State, q.Sort, q.Page = "", "", 0
		return q.Resolve("yo").String() // «me» y «yo» son la misma pestaña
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
		s.fail(w, r, http.StatusInternalServerError, textos.IssuesNNoLeerProyectos.T(r.Context()), err.Error())
		return
	}
	orgs, err := s.orgsOf(ctx, visible)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.IssuesNNoLeerProyectos.T(r.Context()), err.Error())
		return
	}
	refs := map[uuid.UUID]vbase.ProjectRef{}
	cps := make([]conv.Project, 0, len(visible))
	for _, p := range visible {
		org, ok := orgs[p.OrgID]
		if !ok {
			continue
		}
		ref := vbase.ProjectRef{Org: org, Project: p}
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
	vm := vbase.IssueGlobalVM{Projects: refs, Active: tabKey(q), Tabs: globalTabList(ctx, u)}
	vm.IssueListVM = vbase.IssueListVM{Page: s.liteUser(w, r, u, "mis-issues", "Issues", vbase.Crumb{Label: "Issues"}), Q: q, QText: q.String(), Base: "/issues"}
	vm.NoProject = len(cps) == 0
	if q.TooBig {
		vm.Page.Flash, vm.Page.FlashKind = idioma.Mensaje(ctx, issues.ErrFilterTerms), "error"
	}
	switch {
	case q.UsesMe() && u == nil:
		vm.NeedLogin = true
	case !vm.NoProject:
		if vm.Res, vm.More, err = s.issuesGlobalBatch(ctx, cps, q.Resolve(me).WithFactoryNames()); err != nil {
			s.fail(w, r, http.StatusInternalServerError, textos.IssuesNNoLeerIssues.T(r.Context()), err.Error())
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
	lists.load(len(vm.Res.Items), func(n int) (store.Project, string) {
		return vm.Projects[vm.Res.Items[n].ProjectID].Project, vm.Res.Items[n].Title
	})
	for _, i := range vm.Res.Items {
		if ref, ok := vm.Projects[i.ProjectID]; ok {
			vm.Refs[i.ID] = lists.beside(ref.Project, i.Title)
		}
	}
	if kind, text := s.takeIssueFlash(w, r); text != "" && !q.TooBig {
		vm.Page.Flash, vm.Page.FlashKind = text, kind
	}
	s.render(w, r, http.StatusOK, vtrabajo.IssueGlobalView(vm))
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
	vm := vbase.IssueGlobalVM{Active: tabKey(q), Tabs: globalTabList(ctx, u)}
	vm.IssueListVM = vbase.IssueListVM{Q: q, QText: q.String(), Base: "/issues"}
	counted := len(cps) > 0 && !(q.UsesMe() && u == nil)
	if counted {
		var err error
		if vm.Res.Open, vm.Res.Closed, err = s.issues.Counts(ctx, cps, q.Resolve(me).WithFactoryNames()); err != nil {
			s.logErr(r, err)
			http.Error(w, textos.IssuesNNoContarIssues.T(r.Context()), http.StatusInternalServerError)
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
				if n, _, err = s.issues.Counts(ctx, cps, issues.ParseQuery(t.Q).Resolve(me).WithFactoryNames()); err != nil {
					s.logErr(r, err) // la pestaña queda sin número
					n = 0
				}
			}
		}
		if n > 0 {
			tab.Count = strconv.Itoa(n)
		}
	}
	s.render(w, r, http.StatusOK, vtrabajo.IssueGlobalCounts(vm))
}

// workingAcross marca «trabajando» en las filas abiertas: lee las carpetas de cada proyecto de la página (jigd, memorizadas unos segundos).
func (s *Server) workingAcross(r *http.Request, refs map[uuid.UUID]vbase.ProjectRef, items []issues.Issue) map[string]bool {
	type folders struct {
		f    jigd.Folders
		Slug string `json:"-"`
		ok   bool
	}
	seen := map[uuid.UUID]folders{}
	return issues.WorkingSet(func(id uuid.UUID) (jigd.Folders, string, bool) {
		if x, done := seen[id]; done {
			return x.f, x.Slug, x.ok
		}
		ref, known := refs[id]
		if !known || len(seen) >= issuesGlobalPerPageProjects {
			return jigd.Folders{}, "", false
		}
		// Las carpetas de un proyecto del que no se es miembro no se leen (misma regla que el enjambre).
		if u, ok := s.currentUser(r); !ok || !s.isMember(r.Context(), ref.Project, &u) {
			seen[id] = folders{Slug: ref.Project.Slug}
			return jigd.Folders{}, ref.Project.Slug, false
		}
		x := folders{Slug: ref.Project.Slug}
		if st, err := s.loadStatus(r.Context(), ref.Project); err == nil {
			x.f, x.ok = jigd.Folders{Folders: st.Folders}, true
		}
		seen[id] = x
		return x.f, x.Slug, x.ok
	}, items)
}
