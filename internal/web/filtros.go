package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// Filtros guardados de un proyecto (docs/diseno/FILTROS-GUARDADOS.md): la barra de la lista de issues y su pantalla. s.project y
// s.writer comprueban que quien pide lee el proyecto; internal/issues decide qué filtro ve y cuál puede cambiar.

func init() {
	for k, v := range map[string]struct {
		kind string
		text idioma.Texto
	}{
		"filtro-guardado":        {"ok", textos.IssuesIFlashFiltroGuardado},
		"filtro-guardado-amplio": {"aviso", textos.IssuesIFlashFiltroAmplio},
		"filtro-guardado-lleno":  {"aviso", textos.IssuesIFlashFiltroLleno},
		"filtro-guardado-sin":    {"aviso", textos.IssuesIFlashFiltroSinAviso},
		"filtro-borrado":         {"ok", textos.IssuesIFlashFiltroBorrado},
		"filtro-fijado":          {"ok", textos.IssuesIFlashFiltroFijado},
		"filtro-suelto":          {"ok", textos.IssuesIFlashFiltroSuelto},
		"filtro-aviso-si":        {"ok", textos.IssuesIFlashFiltroAvisoSi},
		"filtro-aviso-no":        {"ok", textos.IssuesIFlashFiltroAvisoNo},
		"filtro-no":              {"peligro", textos.IssuesIFlashFiltroNoExiste},
		"filtro-nombre":          {"peligro", textos.IssuesIFlashFiltroNombre},
		"filtro-terminos":        {"peligro", textos.IssuesIFlashFiltroTerminos},
		"filtro-busqueda":        {"peligro", textos.IssuesIFlashFiltroLargo},
		"filtro-repetido":        {"peligro", textos.IssuesIFlashFiltroRepetido},
		"filtro-tope":            {"peligro", textos.IssuesIFlashFiltroTope},
		"filtro-triaje":          {"peligro", textos.IssuesIFlashFiltroTriaje},
		"filtro-avisos":          {"peligro", textos.IssuesIFlashFiltroAvisos},
		"filtro-amplio":          {"peligro", textos.IssuesIFlashFiltroMuchos},
		"filtro-error":           {"peligro", textos.IssuesIFlashFiltroError},
	} {
		issuesImportarFlash(k, v.kind, v.text)
	}
}

// issuesImportarFlash anota el aviso de un código. flashTexts guarda el español.
func issuesImportarFlash(code, kind string, t idioma.Texto) {
	flashTexts[code] = [2]string{kind, t.En(idioma.ES)}
}

// issuesImportarAudit anota el nombre de una acción de la auditoría. vbase.AuditLabels guarda el español.
func issuesImportarAudit(action string, t idioma.Texto) {
	vbase.AuditLabels[action] = t.En(idioma.ES)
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

func (s *Server) filterUser(ctx context.Context, u *store.User, ref vbase.ProjectRef) issues.FilterUser {
	if u == nil {
		return issues.FilterUser{}
	}
	return issues.FilterUser{ID: u.ID, Name: u.Handle, Triage: s.can(ctx, u, authz.ProjectLand, ref)}
}

func (s *Server) filtersPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	pg, err := s.issuePage0(ctx, ref, u, textos.IssuesIFiltroGuardados.T(ctx), vbase.Crumb{Label: textos.IssuesIFiltroGuardados.T(ctx)})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	pg.Active = "filtros"
	if kind, text := s.takeFlash(w, r); text != "" {
		pg.Flash, pg.FlashKind = text, kind
	}
	vm := vbase.FiltersVM{Page: pg, Base: ref.Base() + "/filtros", IssuesBase: ref.Base() + "/issues", Who: s.filterUser(ctx, u, ref)}
	if vm.Filters, err = s.issues.Filters(ctx, convProject(ref), vm.Who); err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.IssuesIFiltroNoLeer.T(ctx), idioma.Mensaje(ctx, err))
		return
	}
	s.render(w, r, http.StatusOK, vbase.FiltersView(vm))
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
func (s *Server) filterBack(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, code string) {
	to := ref.Base() + "/filtros"
	if v := r.FormValue("volver"); strings.HasPrefix(v, ref.Base()+"/") && !strings.ContainsAny(v, "\r\n") {
		to = v
	}
	s.setFlash(w, code)
	http.Redirect(w, r, to, http.StatusSeeOther)
}

func (s *Server) filterCreate(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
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
func (s *Server) filterChange(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User, code string,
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

func (s *Server) filterEdit(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	name, search := r.FormValue("nombre"), r.FormValue("q")
	s.filterChange(w, r, ref, u, "filtro-guardado", func(who issues.FilterUser, id uuid.UUID) error {
		_, err := s.issues.UpdateFilter(r.Context(), convProject(ref), who, id, issues.FilterChange{Name: &name, Search: &search})
		return err
	})
}

// filterPin: campo accion = fijar | quitar.
func (s *Server) filterPin(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	pinned, code := true, "filtro-fijado"
	if r.FormValue("accion") == "quitar" {
		pinned, code = false, "filtro-suelto"
	}
	s.filterChange(w, r, ref, u, code, func(who issues.FilterUser, id uuid.UUID) error {
		_, err := s.issues.UpdateFilter(r.Context(), convProject(ref), who, id, issues.FilterChange{Pinned: &pinned})
		return err
	})
}

func (s *Server) filterDelete(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	s.filterChange(w, r, ref, u, "filtro-borrado", func(who issues.FilterUser, id uuid.UUID) error {
		return s.issues.DeleteFilter(r.Context(), convProject(ref), who, authz.ActorOf(u), id)
	})
}

// filterAlertSet: campo accion = activar | quitar.
func (s *Server) filterAlertSet(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	on, code := r.FormValue("accion") != "quitar", "filtro-aviso-si"
	if !on {
		code = "filtro-aviso-no"
	}
	s.filterChange(w, r, ref, u, code, func(who issues.FilterUser, id uuid.UUID) error {
		return s.issues.SetFilterAlert(r.Context(), convProject(ref), who, id, on)
	})
}
