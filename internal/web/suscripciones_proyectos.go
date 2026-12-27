package web

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
)

// La sección de proyectos de «Mis suscripciones» (docs/diseno/mis-suscripciones.md): los que la persona observa. Mismos topes
// que la de issues y propuestas; de lo que ya no puede leer solo sale cuántos son.

const myWatchesPath = mySubsPath + "/proyectos"

func myWatchLevel(ctx context.Context, key string) string {
	for _, l := range vbase.MyWatchLevels {
		if l.Key == key {
			return l.Label.T(ctx)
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
func (s *Server) myReleases(ctx context.Context, u store.User) ([]vbase.MyReleaseRow, error) {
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
	refs := map[uuid.UUID]vbase.ProjectRef{}
	for _, p := range visible {
		if org, ok := orgs[p.OrgID]; ok {
			refs[p.ID] = vbase.ProjectRef{Org: org, Project: p}
		}
	}
	var rows []vbase.MyReleaseRow
	for _, w := range list {
		ref, ok := refs[w.Project]
		if !ok {
			continue
		}
		var what []string
		if w.Releases {
			what = append(what, textos.EnjambreAccesoObsVersionesNuevas.T(ctx))
		}
		for _, m := range w.Markers {
			what = append(what, "@"+m)
		}
		rows = append(rows, vbase.MyReleaseRow{Project: ui.FullName(ref.Org.Slug, ref.Project.Slug), Href: ref.Base() + "/avisos-de-version", What: strings.Join(what, ", ")})
	}
	slices.SortFunc(rows, func(a, b vbase.MyReleaseRow) int { return cmp.Compare(a.Project, b.Project) })
	return rows, nil
}

// myWatches separa lo que observa en lo que puede leer (por nombre) y los ids de lo que no.
func (s *Server) myWatches(ctx context.Context, u store.User) (rows []vbase.MyWatchRow, gone []uuid.UUID, err error) {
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
	refs := map[uuid.UUID]vbase.ProjectRef{}
	for _, p := range visible {
		if org, ok := orgs[p.OrgID]; ok {
			refs[p.ID] = vbase.ProjectRef{Org: org, Project: p}
		}
	}
	for _, w := range list {
		ref, ok := refs[w.Project]
		if !ok {
			gone = append(gone, w.Project)
			continue
		}
		rows = append(rows, vbase.MyWatchRow{
			Value: w.Project.String(), Project: ui.FullName(ref.Org.Slug, ref.Project.Slug),
			Href: ref.Base(), Level: myWatchLevel(ctx, w.Level),
		})
	}
	slices.SortFunc(rows, func(a, b vbase.MyWatchRow) int {
		return cmp.Or(cmp.Compare(a.Project, b.Project), cmp.Compare(a.Value, b.Value))
	})
	return rows, gone, nil
}

func (s *Server) myWatchesPage(w http.ResponseWriter, r *http.Request, u store.User) {
	rows, gone, err := s.myWatches(r.Context(), u)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.EnjambreAccesoSubNoLeimos.T(r.Context()), err.Error())
		return
	}
	vm := vbase.MyWatchesVM{Total: len(rows), Hidden: len(gone)}
	if vm.Releases, err = s.myReleases(r.Context(), u); err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.EnjambreAccesoSubNoLeimos.T(r.Context()), err.Error())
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
	vm.Page = s.liteUser(w, r, &u, "avisos", textos.EnjambreAccesoObsTitulo.T(r.Context()), vbase.Crumb{Label: textos.BarraAvisos.T(r.Context()), Href: "/avisos"},
		vbase.Crumb{Label: textos.EnjambreAccesoMisSuscripciones.T(r.Context()), Href: mySubsPath}, vbase.Crumb{Label: textos.ComunProyectos.T(r.Context())})
	s.render(w, r, http.StatusOK, vbase.MyWatchesView(vm))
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
		s.fail(w, r, http.StatusBadRequest, textos.EnjambreAccesoFormularioIlegible.T(r.Context()), err.Error())
		return
	}
	back := r.PostForm.Get("volver")
	if !strings.HasPrefix(back, myWatchesPath+"?") {
		back = myWatchesPath
	}
	back = local(back, myWatchesPath)
	ids, ok := myWatchRefs(r.PostForm["p"])
	if !ok {
		s.fail(w, r, http.StatusBadRequest, textos.EnjambreAccesoFormularioIlegible.T(ctx), textos.EnjambreAccesoMarcaComoMucho.T(ctx, conv.MySubsMaxBulk))
		return
	}
	var n int
	var err error
	var done idioma.Con1[int]
	switch r.PostForm.Get("accion") {
	case "dejar":
		n, err = s.com.Unwatch(ctx, u.ID, ids)
		done = textos.EnjambreAccesoObsDejaste
	case "nivel":
		level := r.PostForm.Get("nivel")
		if !slices.ContainsFunc(vbase.MyWatchLevels, func(l struct {
			Key   string
			Label idioma.Texto
		}) bool {
			return l.Key == level
		}) {
			s.avisoSet(w, "error", textos.EnjambreAccesoObsElige.T(ctx))
			http.Redirect(w, r, back, http.StatusSeeOther)
			return
		}
		// El nivel solo se cambia en lo que puede leer.
		visible, verr := s.authz.VisibleAmong(ctx, actorOf(&u), ids)
		if verr != nil {
			s.fail(w, r, http.StatusInternalServerError, textos.EnjambreAccesoNoLeimosProyectos.T(ctx), verr.Error())
			return
		}
		readable := make([]uuid.UUID, len(visible))
		for i, p := range visible {
			readable[i] = p.ID
		}
		n, err = s.com.SetWatchLevels(ctx, u.ID, readable, level)
		done = textos.EnjambreAccesoObsNivelCambiado
	case "limpiar":
		if authz.Narrowed(ctx, u.ID) {
			s.avisoSet(w, "error", textos.EnjambreAccesoObsSoloUnaOrg.T(ctx))
			http.Redirect(w, r, back, http.StatusSeeOther)
			return
		}
		_, gone, perr := s.myWatches(ctx, u)
		if perr != nil {
			s.fail(w, r, http.StatusInternalServerError, textos.EnjambreAccesoSubNoLeimos.T(ctx), perr.Error())
			return
		}
		n, err = s.com.Unwatch(ctx, u.ID, gone)
		done = textos.EnjambreAccesoObsQuitados
	default:
		s.fail(w, r, http.StatusBadRequest, textos.EnjambreAccesoFormularioIlegible.T(ctx), textos.EnjambreAccesoAccionNoExiste.T(ctx))
		return
	}
	switch {
	case err != nil:
		s.fail(w, r, http.StatusInternalServerError, textos.EnjambreAccesoSubNoCambiamos.T(ctx), err.Error())
		return
	case n == 0:
		s.avisoSet(w, "error", textos.EnjambreAccesoObsNadaCambio.T(ctx))
	default:
		s.avisoSet(w, "ok", done.T(ctx, n))
	}
	http.Redirect(w, r, back, http.StatusSeeOther)
}
