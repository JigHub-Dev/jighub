package web

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/store"
	"jighub/internal/web/ui"
)

// La sección de proyectos de «Mis suscripciones» (docs/diseno/mis-suscripciones.md): los que la persona observa. Mismos topes
// que la de issues y propuestas; de lo que ya no puede leer solo sale cuántos son.

const myWatchesPath = mySubsPath + "/proyectos"

// MyWatchesVM es el dato de la pantalla.
type MyWatchesVM struct {
	Page           Page
	Rows           []MyWatchRow
	Total, PageNum int
	Prev, Next     string
	Back           string
	Hidden         int // observados que ahora no puede leer
	CanClean       bool
	Releases       []MyReleaseRow // versiones y marcadores que vigila, en lo que puede leer
}

// MyReleaseRow es un proyecto del que le avisan de versiones o marcadores.
type MyReleaseRow struct{ Project, Href, What string }

// MyWatchRow es una fila.
type MyWatchRow struct{ Value, Project, Href, Level string }

func (vm MyWatchesVM) totalLine() string {
	if vm.Total == 1 {
		return "1 proyecto"
	}
	return fmt.Sprintf("%d proyectos", vm.Total)
}

func (vm MyWatchesVM) hiddenLine() string {
	if vm.Hidden == 1 {
		return "Observas 1 proyecto que ahora no puedes leer."
	}
	return fmt.Sprintf("Observas %d proyectos que ahora no puedes leer.", vm.Hidden)
}

// myWatchLevels son los niveles, en el orden del desplegable.
var myWatchLevels = []struct{ Key, Label string }{
	{community.WatchExceptions, "Solo lo importante"},
	{community.WatchAll, "Todo"},
	{community.WatchNone, "Nada (silencio)"},
}

func myWatchLevel(key string) string {
	for _, l := range myWatchLevels {
		if l.Key == key {
			return l.Label
		}
	}
	return key
}

func myWatchesHref(page int) string {
	if page > 1 {
		return myWatchesPath + "?pagina=" + strconv.Itoa(page)
	}
	return myWatchesPath
}

// myReleases son las versiones y marcadores que vigila en los proyectos que puede leer, por nombre de proyecto.
func (s *Server) myReleases(ctx context.Context, u store.User) ([]MyReleaseRow, error) {
	list, err := s.relWatches().Mine(ctx, u.ID)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	ids := make([]uuid.UUID, len(list))
	for i, w := range list {
		ids[i] = w.Project
	}
	visible, err := s.authz.VisibleAmong(ctx, actorOf(&u), ids)
	if err != nil {
		return nil, err
	}
	orgs, err := s.orgsOf(ctx, visible)
	if err != nil {
		return nil, err
	}
	refs := map[uuid.UUID]ProjectRef{}
	for _, p := range visible {
		if org, ok := orgs[p.OrgID]; ok {
			refs[p.ID] = ProjectRef{Org: org, Project: p}
		}
	}
	var rows []MyReleaseRow
	for _, w := range list {
		ref, ok := refs[w.Project]
		if !ok {
			continue
		}
		var what []string
		if w.Releases {
			what = append(what, "versiones nuevas")
		}
		for _, m := range w.Markers {
			what = append(what, "@"+m)
		}
		rows = append(rows, MyReleaseRow{Project: ui.FullName(ref.Org.Slug, ref.Project.Slug), Href: ref.Base() + "/avisos-de-version", What: strings.Join(what, ", ")})
	}
	slices.SortFunc(rows, func(a, b MyReleaseRow) int { return cmp.Compare(a.Project, b.Project) })
	return rows, nil
}

// myWatches separa lo que observa en lo que puede leer (por nombre) y los ids de lo que no.
func (s *Server) myWatches(ctx context.Context, u store.User) (rows []MyWatchRow, gone []uuid.UUID, err error) {
	list, err := s.com.MyWatches(ctx, u.ID)
	if err != nil {
		return nil, nil, err
	}
	ids := make([]uuid.UUID, len(list))
	for i, w := range list {
		ids[i] = w.Project
	}
	visible, err := s.authz.VisibleAmong(ctx, actorOf(&u), ids)
	if err != nil {
		return nil, nil, err
	}
	orgs, err := s.orgsOf(ctx, visible)
	if err != nil {
		return nil, nil, err
	}
	refs := map[uuid.UUID]ProjectRef{}
	for _, p := range visible {
		if org, ok := orgs[p.OrgID]; ok {
			refs[p.ID] = ProjectRef{Org: org, Project: p}
		}
	}
	for _, w := range list {
		ref, ok := refs[w.Project]
		if !ok {
			gone = append(gone, w.Project)
			continue
		}
		rows = append(rows, MyWatchRow{
			Value: w.Project.String(), Project: ui.FullName(ref.Org.Slug, ref.Project.Slug),
			Href: ref.Base(), Level: myWatchLevel(w.Level),
		})
	}
	slices.SortFunc(rows, func(a, b MyWatchRow) int {
		return cmp.Or(cmp.Compare(a.Project, b.Project), cmp.Compare(a.Value, b.Value))
	})
	return rows, gone, nil
}

func (s *Server) myWatchesPage(w http.ResponseWriter, r *http.Request, u store.User) {
	rows, gone, err := s.myWatches(r.Context(), u)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer tus suscripciones", err.Error())
		return
	}
	vm := MyWatchesVM{Total: len(rows), Hidden: len(gone)}
	if vm.Releases, err = s.myReleases(r.Context(), u); err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer tus suscripciones", err.Error())
		return
	}
	vm.CanClean = vm.Hidden > 0 && !authz.Narrowed(r.Context(), u.ID)
	vm.PageNum, _ = strconv.Atoi(r.URL.Query().Get("pagina"))
	vm.PageNum = min(max(vm.PageNum, 1), conv.MySubsMaxPage)
	from := (vm.PageNum - 1) * conv.MySubsPageSize
	if from >= len(rows) && vm.PageNum > 1 { // se quitó la última de la página
		http.Redirect(w, r, myWatchesPath, http.StatusSeeOther)
		return
	}
	to := min(from+conv.MySubsPageSize, len(rows))
	vm.Rows = rows[from:to]
	vm.Back = myWatchesHref(vm.PageNum)
	if vm.PageNum > 1 {
		vm.Prev = myWatchesHref(vm.PageNum - 1)
	}
	if vm.PageNum < conv.MySubsMaxPage && to < len(rows) {
		vm.Next = myWatchesHref(vm.PageNum + 1)
	}
	vm.Page = s.liteUser(w, r, &u, "avisos", "Proyectos que observas", Crumb{Label: "Avisos", Href: "/avisos"},
		Crumb{Label: "Mis suscripciones", Href: mySubsPath}, Crumb{Label: "Proyectos"})
	s.render(w, r, http.StatusOK, myWatchesView(vm))
}

// myWatchRefs lee las casillas marcadas; false: el envío no es de este formulario.
func myWatchRefs(values []string) ([]uuid.UUID, bool) {
	if len(values) > conv.MySubsMaxBulk {
		return nil, false
	}
	ids := make([]uuid.UUID, 0, len(values))
	for _, v := range values {
		id, err := uuid.Parse(v)
		if err != nil {
			return nil, false
		}
		ids = append(ids, id)
	}
	return ids, true
}

func (s *Server) myWatchesDo(w http.ResponseWriter, r *http.Request, u store.User) {
	ctx := r.Context()
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		s.fail(w, r, http.StatusBadRequest, "Formulario ilegible", err.Error())
		return
	}
	back := r.PostForm.Get("volver")
	if !strings.HasPrefix(back, myWatchesPath+"?") {
		back = myWatchesPath
	}
	back = local(back, myWatchesPath)
	ids, ok := myWatchRefs(r.PostForm["p"])
	if !ok {
		s.fail(w, r, http.StatusBadRequest, "Formulario ilegible", "Marca como mucho "+strconv.Itoa(conv.MySubsMaxBulk)+" de la lista.")
		return
	}
	var n int
	var err error
	var done string
	switch r.PostForm.Get("accion") {
	case "dejar":
		n, err = s.com.Unwatch(ctx, u.ID, ids)
		done = "Dejaste de observar: %d."
	case "nivel":
		level := r.PostForm.Get("nivel")
		if !slices.ContainsFunc(myWatchLevels, func(l struct{ Key, Label string }) bool { return l.Key == level }) {
			s.avisoSet(w, "error", "Elige a qué nivel cambiar.")
			http.Redirect(w, r, back, http.StatusSeeOther)
			return
		}
		// El nivel solo se cambia en lo que puede leer.
		visible, verr := s.authz.VisibleAmong(ctx, actorOf(&u), ids)
		if verr != nil {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos leer tus proyectos", verr.Error())
			return
		}
		readable := make([]uuid.UUID, len(visible))
		for i, p := range visible {
			readable[i] = p.ID
		}
		n, err = s.com.SetWatchLevels(ctx, u.ID, readable, level)
		done = "Nivel cambiado: %d."
	case "limpiar":
		if authz.Narrowed(ctx, u.ID) {
			s.avisoSet(w, "error", "Esta sesión solo ve una organización: entra con tu cuenta completa para quitarlos.")
			http.Redirect(w, r, back, http.StatusSeeOther)
			return
		}
		_, gone, perr := s.myWatches(ctx, u)
		if perr != nil {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos leer tus suscripciones", perr.Error())
			return
		}
		n, err = s.com.Unwatch(ctx, u.ID, gone)
		done = "Quitados: %d."
	default:
		s.fail(w, r, http.StatusBadRequest, "Formulario ilegible", "Esa acción no existe.")
		return
	}
	switch {
	case err != nil:
		s.fail(w, r, http.StatusInternalServerError, "No pudimos cambiar tus suscripciones", err.Error())
		return
	case n == 0:
		s.avisoSet(w, "error", "No cambió nada: marca al menos un proyecto de la lista.")
	default:
		s.avisoSet(w, "ok", fmt.Sprintf(done, n))
	}
	http.Redirect(w, r, back, http.StatusSeeOther)
}
