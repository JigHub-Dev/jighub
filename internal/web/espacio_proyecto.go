package web

// Ajustes → Espacio de un proyecto: qué ocupa, desglosado, para quien lo administra (internal/espacio/desglose.go), y liberar lo
// antiguo de las ejecuciones (internal/tasks/liberar.go).

import (
	"net/http"
	"strconv"

	"jighub/internal/authz"
	"jighub/internal/quota"
	"jighub/internal/store"
	"jighub/internal/tasks"
)

// freeDefaultDays es la antigüedad que se propone al abrir la página.
const freeDefaultDays = 30

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, _, p *http.ServeMux) {
		p.HandleFunc("GET /{org}/{proj}/ajustes/espacio", s.project(s.projectSpacePage))
		p.HandleFunc("POST /{org}/{proj}/ajustes/espacio/liberar", s.project(s.projectSpaceFree))
	})
}

// ProjectSpaceVM es la pantalla.
type ProjectSpaceVM struct {
	PS                ProjectSettingsVM
	Total             string
	Filas             []EspacioFila
	Stale, Unmeasured bool
	// Free es el apartado «Liberar»; nil si quien mira no puede borrar ejecuciones.
	Free *ProjectFreeVM
}

// ProjectFreeVM es lo que se borraría con lo elegido.
type ProjectFreeVM struct {
	Days      int
	FilesOnly bool
	Summary   string
	Any       bool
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

func freeSummary(c tasks.Cleanup) string {
	if c.Runs == 0 {
		return "No hay nada que borrar con esa antigüedad."
	}
	var out string
	if c.FilesOnly {
		out = "Se borrarían " + plural(c.Files, "archivo", "archivos") + " de " + plural(c.Runs, "ejecución", "ejecuciones") + ": " + quota.Size(c.Bytes()) + "."
	} else {
		out = "Se borrarían " + plural(c.Runs, "ejecución", "ejecuciones") + " con sus registros y " + plural(c.Files, "archivo", "archivos") + ": " + quota.Size(c.Bytes()) + "."
	}
	if c.Runs > c.Batch() {
		out += " De una vez se llevan " + strconv.Itoa(c.Batch()) + ", las más viejas primero."
	}
	return out
}

func (s *Server) projectSpacePage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	base, _, ok := s.settingsBase(w, r, ref, u, "espacio", "Espacio")
	if !ok {
		return
	}
	b, err := s.space.Breakdown(r.Context(), ref.Project)
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, "No pudimos medir el espacio", "Es un fallo nuestro; inténtalo de nuevo.")
		return
	}
	vm := ProjectSpaceVM{PS: base, Total: quota.Size(b.Total), Stale: b.Stale, Unmeasured: b.Unmeasured}
	for _, x := range b.Parts {
		vm.Filas = append(vm.Filas, EspacioFila{Name: x.Name, Detail: x.Note, Bytes: x.Bytes})
	}
	if runs := s.TaskRuns(); runs != nil && runs.Secrets.CanAdmin(r.Context(), authz.ActorOf(*u), ref.Project) {
		days, filesOnly, _ := freeChoice(r.URL.Query().Get("dias"), r.URL.Query().Get("que"))
		c, err := runs.CleanupPreview(r.Context(), ref.Project, days, filesOnly)
		if err != nil {
			s.logErr(r, err)
			s.fail(w, r, http.StatusInternalServerError, "No pudimos mirar las ejecuciones", "Es un fallo nuestro; inténtalo de nuevo.")
			return
		}
		vm.Free = &ProjectFreeVM{Days: days, FilesOnly: filesOnly, Summary: freeSummary(c), Any: c.Runs > 0}
	}
	s.render(w, r, http.StatusOK, projectSpaceView(vm))
}

// projectSpaceFree borra para siempre lo antiguo de las ejecuciones. Solo una persona que administra (tasks.Free lo comprueba).
func (s *Server) projectSpaceFree(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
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
		s.avisoSet(w, "peligro", "No se borró nada: los días van de 0 a 365.")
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
	done := "Borradas " + plural(c.Runs, "ejecución", "ejecuciones") + ": " + quota.Size(c.Bytes()) + " libres."
	if filesOnly {
		done = "Borrados " + plural(c.Files, "archivo", "archivos") + ": " + quota.Size(c.Bytes()) + " libres."
	}
	s.finish(w, r, page, nil, done)
}
