package web

// Ajustes → Espacio de un proyecto: qué ocupa, desglosado, para quien lo administra (internal/espacio/desglose.go), y liberar lo
// antiguo de las ejecuciones (internal/tasks/liberar.go).

import (
	"context"
	"net/http"
	"strconv"

	"jighub/internal/authz"
	"jighub/internal/quota"
	"jighub/internal/store"
	"jighub/internal/tasks"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vadmin"
	"jighub/internal/web/vistas/vbase"
)

// freeDefaultDays es la antigüedad que se propone al abrir la página.
const freeDefaultDays = 30

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, _, p *http.ServeMux) {
		p.HandleFunc("GET /{org}/{proj}/ajustes/espacio", s.project(s.projectSpacePage))
		p.HandleFunc("POST /{org}/{proj}/ajustes/espacio/liberar", s.project(s.projectSpaceFree))
	})
}

// freeChoice lee la antigüedad y qué se borra; ok en falso si los días no son un número de 0 a 365.
func freeChoice(dias, que string) (days int, filesOnly, ok bool) {
	days = freeDefaultDays
	if dias != "" {
		n, err := strconv.Atoi(dias)
		if err != nil || n < 0 || n > tasks.MaxRunDays {
			return freeDefaultDays, que == "archivos", false
		}
		days = n
	}
	return days, que == "archivos", true
}

func freeSummary(ctx context.Context, c tasks.Cleanup) string {
	if c.Runs == 0 {
		return textos.OrgCNadaQueBorrar.T(ctx)
	}
	files, runs := textos.OrgCNArchivos.T(ctx, c.Files), textos.OrgCNEjecuciones.T(ctx, c.Runs)
	size := textos.OrgCTamano(ctx, quota.Size(c.Bytes()))
	var out string
	if c.FilesOnly {
		out = textos.OrgCSeBorrarianArchivos.T(ctx, files, runs, size)
	} else {
		out = textos.OrgCSeBorrarianRuns.T(ctx, runs, files, size)
	}
	if c.Runs > c.Batch() {
		out += " " + textos.OrgCDeUnaVez.T(ctx, strconv.Itoa(c.Batch()))
	}
	return out
}

func (s *Server) projectSpacePage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	base, _, ok := s.settingsBase(w, r, ref, u, "espacio", textos.OrgAStorage.T(r.Context()))
	if !ok {
		return
	}
	b, err := s.space.Breakdown(r.Context(), ref.Project)
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, textos.OrgCNoPudimosMedir.T(r.Context()), textos.OrgCFalloReintenta.T(r.Context()))
		return
	}
	vm := vadmin.ProjectSpaceVM{PS: base, Total: textos.OrgCTamano(r.Context(), quota.Size(b.Total)), Stale: b.Stale, Unmeasured: b.Unmeasured}
	for _, x := range b.Parts {
		vm.Filas = append(vm.Filas, vadmin.EspacioFila{Name: x.NameIn(r.Context()), Detail: x.NoteIn(r.Context()), Bytes: x.Bytes})
	}
	if runs := s.TaskRuns(); runs != nil && runs.Secrets.CanAdmin(r.Context(), authz.ActorOf(*u), ref.Project) {
		days, filesOnly, _ := freeChoice(r.URL.Query().Get("dias"), r.URL.Query().Get("que"))
		c, err := runs.CleanupPreview(r.Context(), ref.Project, days, filesOnly)
		if err != nil {
			s.logErr(r, err)
			s.fail(w, r, http.StatusInternalServerError, textos.OrgCNoPudimosEjecuciones.T(r.Context()), textos.OrgCFalloReintenta.T(r.Context()))
			return
		}
		vm.Free = &vadmin.ProjectFreeVM{Days: days, FilesOnly: filesOnly, Summary: freeSummary(r.Context(), c), Any: c.Runs > 0}
	}
	s.render(w, r, http.StatusOK, vadmin.ProjectSpaceView(vm))
}

// projectSpaceFree borra para siempre lo antiguo de las ejecuciones. Solo una persona que administra (tasks.Free lo comprueba).
func (s *Server) projectSpaceFree(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if u == nil {
		s.toLogin(w, r)
		return
	}
	runs := s.TaskRuns()
	if runs == nil {
		s.notFound(w, r)
		return
	}
	actor, ok := s.taskMember(w, r, ref, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	page := ref.Base() + "/ajustes/espacio"
	days, filesOnly, good := freeChoice(formVal(r, "dias"), formVal(r, "que"))
	if !good || formVal(r, "dias") == "" {
		s.avisoSet(w, "peligro", textos.OrgCDiasRango.T(r.Context()))
		http.Redirect(w, r, page, http.StatusSeeOther)
		return
	}
	if !s.confirmed(w, r, page) {
		return
	}
	c, err := runs.Free(r.Context(), ref.Project, actor, clientIP(r), days, filesOnly)
	if err != nil {
		s.finish(w, r, page, err, "")
		return
	}
	s.space.Rebalance(r.Context(), ref.Project.OrgID) // lo liberado vuelve a los topes de jig
	size := textos.OrgCTamano(r.Context(), quota.Size(c.Bytes()))
	done := textos.OrgCRunsBorradas.T(r.Context(), textos.OrgCNEjecuciones.T(r.Context(), c.Runs), size)
	if filesOnly {
		done = textos.OrgCArchivosBorrados.T(r.Context(), textos.OrgCNArchivos.T(r.Context(), c.Files), size)
	}
	s.finish(w, r, page, nil, done)
}
