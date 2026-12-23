package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/issues"
	"jighub/internal/store"
)

// Filtros guardados de un proyecto (docs/diseno/FILTROS-GUARDADOS.md): la barra de la lista de issues y su pantalla. s.project y
// s.writer comprueban que quien pide lee el proyecto; internal/issues decide qué filtro ve y cuál puede cambiar.

func init() {
	for k, v := range map[string][2]string{
		"filtro-guardado":        {"ok", "Filtro guardado."},
		"filtro-guardado-amplio": {"aviso", "Filtro guardado sin aviso: tiene más de 500 issues. Estrecha la búsqueda y actívalo después."},
		"filtro-guardado-lleno":  {"aviso", "Filtro guardado sin aviso: ya tienes 10 con aviso en este proyecto."},
		"filtro-guardado-sin":    {"aviso", "Filtro guardado, pero no pudimos activar el aviso. Actívalo desde Filtros."},
		"filtro-borrado":         {"ok", "Filtro borrado."},
		"filtro-fijado":          {"ok", "Filtro fijado en la lista de issues."},
		"filtro-suelto":          {"ok", "Filtro quitado de la lista de issues. Sigue en Filtros."},
		"filtro-aviso-si":        {"ok", "Te avisaremos de los issues que entren desde ahora en este filtro."},
		"filtro-aviso-no":        {"ok", "Ya no te avisaremos de este filtro."},
		"filtro-no":              {"peligro", "Ese filtro ya no existe."},
		"filtro-nombre":          {"peligro", "Ponle un nombre de 1 a 60 caracteres."},
		"filtro-terminos":        {"peligro", "Son demasiados valores: como mucho 20 en cada calificador."},
		"filtro-busqueda":        {"peligro", "La búsqueda del filtro debe tener entre 1 y 500 caracteres."},
		"filtro-repetido":        {"peligro", "Ya hay un filtro con ese nombre. Elige otro."},
		"filtro-tope":            {"peligro", "Llegaste a los 20 filtros de esa lista. Borra alguno para guardar otro."},
		"filtro-triaje":          {"peligro", "Los filtros compartidos los cambia quien puede clasificar issues."},
		"filtro-avisos":          {"peligro", "Ya tienes 10 filtros con aviso en este proyecto. Apaga alguno."},
		"filtro-amplio":          {"peligro", "Ese filtro tiene más de 500 issues. Estrecha la búsqueda para activar el aviso."},
		"filtro-error":           {"peligro", "No pudimos guardar el cambio. Vuelve a intentarlo."},
	} {
		flashTexts[k] = v
	}
}

func (s *Server) routesFilters(p *http.ServeMux) {
	b := "/{org}/{proj}/filtros"
	p.HandleFunc("GET "+b, s.project(s.filtersPage))
	p.HandleFunc("POST "+b, s.project(s.writer(authz.ProjectRead, s.filterCreate)))
	p.HandleFunc("POST "+b+"/{id}/editar", s.project(s.writer(authz.ProjectRead, s.filterEdit)))
	p.HandleFunc("POST "+b+"/{id}/fijar", s.project(s.writer(authz.ProjectRead, s.filterPin)))
	p.HandleFunc("POST "+b+"/{id}/borrar", s.project(s.writer(authz.ProjectRead, s.filterDelete)))
	p.HandleFunc("POST "+b+"/{id}/aviso", s.project(s.writer(authz.ProjectRead, s.filterAlertSet)))
}

// FiltersVM es el dato de la pantalla de filtros guardados.
type FiltersVM struct {
	Page
	Base       string // /org/proyecto/filtros
	IssuesBase string
	Who        issues.FilterUser
	Filters    []issues.SavedFilter
}

func (s *Server) filterUser(ctx context.Context, u *store.User, ref ProjectRef) issues.FilterUser {
	if u == nil {
		return issues.FilterUser{}
	}
	return issues.FilterUser{ID: u.ID, Name: u.Handle, Triage: s.can(ctx, u, authz.ProjectLand, ref)}
}

func (s *Server) filtersPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	pg, err := s.issuePage0(ctx, ref, u, "Filtros guardados", Crumb{Label: "Filtros guardados"})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	pg.Active = "filtros"
	if kind, text := s.takeFlash(w, r); text != "" {
		pg.Flash, pg.FlashKind = text, kind
	}
	vm := FiltersVM{Page: pg, Base: ref.Base() + "/filtros", IssuesBase: ref.Base() + "/issues", Who: s.filterUser(ctx, u, ref)}
	if vm.Filters, err = s.issues.Filters(ctx, convProject(ref), vm.Who); err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los filtros", err.Error())
		return
	}
	s.render(w, r, http.StatusOK, filtersView(vm))
}

func filterFlash(ctx context.Context, err error) string {
	switch {
	case errors.Is(err, issues.ErrFilter):
		return "filtro-no"
	case errors.Is(err, issues.ErrFilterName):
		return "filtro-nombre"
	case errors.Is(err, issues.ErrFilterSearch):
		return "filtro-busqueda"
	case errors.Is(err, issues.ErrFilterTerms):
		return "filtro-terminos"
	case errors.Is(err, issues.ErrFilterTaken):
		return "filtro-repetido"
	case errors.Is(err, issues.ErrFilterLimit):
		return "filtro-tope"
	case errors.Is(err, issues.ErrFilterTriage):
		return "filtro-triaje"
	case errors.Is(err, issues.ErrFilterAlertLimit):
		return "filtro-avisos"
	case errors.Is(err, issues.ErrFilterBroad):
		return "filtro-amplio"
	}
	slog.ErrorContext(ctx, "filtros: no se pudo guardar", "error", err)
	return "filtro-error"
}

// filterBack vuelve a donde estaba el formulario (la lista o la pantalla de filtros), siempre dentro del proyecto.
func (s *Server) filterBack(w http.ResponseWriter, r *http.Request, ref ProjectRef, code string) {
	to := ref.Base() + "/filtros"
	if v := r.FormValue("volver"); strings.HasPrefix(v, ref.Base()+"/") && !strings.ContainsAny(v, "\r\n") {
		to = v
	}
	s.setFlash(w, code)
	http.Redirect(w, r, to, http.StatusSeeOther)
}

func (s *Server) filterCreate(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	ctx, p := r.Context(), convProject(ref)
	who := s.filterUser(ctx, &u, ref)
	f, err := s.issues.CreateFilter(ctx, p, who, issues.NewFilter{
		Name: r.FormValue("nombre"), Search: r.FormValue("q"), Shared: r.FormValue("compartido") != "", Pinned: r.FormValue("fijar") != "",
	})
	if err != nil {
		s.filterBack(w, r, ref, filterFlash(ctx, err))
		return
	}
	code := "filtro-guardado"
	if r.FormValue("aviso") != "" {
		switch err := s.issues.SetFilterAlert(ctx, p, who, f.ID, true); {
		case errors.Is(err, issues.ErrFilterBroad):
			code = "filtro-guardado-amplio"
		case errors.Is(err, issues.ErrFilterAlertLimit):
			code = "filtro-guardado-lleno"
		case err != nil:
			slog.ErrorContext(ctx, "filtros: no se pudo activar el aviso", "error", err)
			code = "filtro-guardado-sin"
		}
	}
	s.filterBack(w, r, ref, code)
}

// filterChange aplica un cambio al filtro de la ruta.
func (s *Server) filterChange(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User, code string,
	do func(issues.FilterUser, uuid.UUID) error) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.filterBack(w, r, ref, "filtro-no")
		return
	}
	ctx := r.Context()
	if err := do(s.filterUser(ctx, &u, ref), id); err != nil {
		code = filterFlash(ctx, err)
	}
	s.filterBack(w, r, ref, code)
}

func (s *Server) filterEdit(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	name, search := r.FormValue("nombre"), r.FormValue("q")
	s.filterChange(w, r, ref, u, "filtro-guardado", func(who issues.FilterUser, id uuid.UUID) error {
		_, err := s.issues.UpdateFilter(r.Context(), convProject(ref), who, id, issues.FilterChange{Name: &name, Search: &search})
		return err
	})
}

// filterPin: campo accion = fijar | quitar.
func (s *Server) filterPin(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	pinned, code := true, "filtro-fijado"
	if r.FormValue("accion") == "quitar" {
		pinned, code = false, "filtro-suelto"
	}
	s.filterChange(w, r, ref, u, code, func(who issues.FilterUser, id uuid.UUID) error {
		_, err := s.issues.UpdateFilter(r.Context(), convProject(ref), who, id, issues.FilterChange{Pinned: &pinned})
		return err
	})
}

func (s *Server) filterDelete(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	s.filterChange(w, r, ref, u, "filtro-borrado", func(who issues.FilterUser, id uuid.UUID) error {
		return s.issues.DeleteFilter(r.Context(), convProject(ref), who, authz.ActorOf(u), id)
	})
}

// filterAlertSet: campo accion = activar | quitar.
func (s *Server) filterAlertSet(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	on, code := r.FormValue("accion") != "quitar", "filtro-aviso-si"
	if !on {
		code = "filtro-aviso-no"
	}
	s.filterChange(w, r, ref, u, code, func(who issues.FilterUser, id uuid.UUID) error {
		return s.issues.SetFilterAlert(r.Context(), convProject(ref), who, id, on)
	})
}

// shownFilters son los de la barra de la lista: los fijados y, si se está mirando uno sin fijar, ese.
func shownFilters(all []issues.SavedFilter, q string) []issues.SavedFilter {
	var out []issues.SavedFilter
	for _, f := range all {
		if f.Pinned || f.Search == q {
			out = append(out, f)
		}
	}
	return out
}

// savedAs dice si la búsqueda que se mira ya está guardada: entonces no se ofrece guardarla otra vez.
func savedAs(all []issues.SavedFilter, q string) bool {
	for _, f := range all {
		if f.Search == q {
			return true
		}
	}
	return false
}

func filtersOf(all []issues.SavedFilter, shared bool) []issues.SavedFilter {
	var out []issues.SavedFilter
	for _, f := range all {
		if f.Shared == shared {
			out = append(out, f)
		}
	}
	return out
}

func filterConfirm(f issues.SavedFilter) string {
	if f.Shared {
		return "¿Borrar «" + f.Name + "» para todo el proyecto? También se apagan sus avisos."
	}
	return "¿Borrar «" + f.Name + "»? También se apaga su aviso."
}
