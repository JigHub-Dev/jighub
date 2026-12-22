package web

// Ajustes → Automatizaciones → Issues que se repiten (docs/diseno/issues-repetidos.md). Los permisos los comprueba
// internal/automations en cada operación; settingsBase ya pide `project.settings` para ver la pantalla.

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/automations"
	"jighub/internal/issues"
	"jighub/internal/store"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, _, p *http.ServeMux) {
		p.HandleFunc("GET /{org}/{proj}/ajustes/issues-repetidos", s.project(s.recurringPage))
		p.HandleFunc("POST /{org}/{proj}/ajustes/issues-repetidos", s.project(s.writer(authz.ProjectSettings, s.recurringCreate)))
		p.HandleFunc("POST /{org}/{proj}/ajustes/issues-repetidos/{id}/{accion}", s.project(s.writer(authz.ProjectSettings, s.recurringAction)))
	})
}

// recurringForm es lo escrito en el formulario de una repetición nueva.
type recurringForm struct {
	Title, Body, Template, Assignees, Type string
	Labels                                 []string
	Every                                  string // semana | mes
	Weekday, Day, Hour                     string
}

var defaultRecurringForm = recurringForm{Every: "semana", Weekday: "1", Day: "1", Hour: "9"}

// number es el entero escrito, o -1 (que ninguna fecha admite).
func number(s string) int {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return -1
	}
	return n
}

func (f recurringForm) input() automations.RecurringInput {
	in := automations.RecurringInput{Title: f.Title, Body: f.Body, Template: f.Template, Labels: f.Labels, Type: f.Type,
		Hour: number(f.Hour), Weekday: number(f.Weekday), Day: number(f.Day)}
	switch f.Every {
	case "semana":
		in.Every = automations.EveryWeek
	case "mes":
		in.Every = automations.EveryMonth
	}
	for _, a := range strings.Split(f.Assignees, ",") {
		if a = strings.TrimSpace(a); a != "" {
			in.Assignees = append(in.Assignees, a)
		}
	}
	return in
}

// RecurringVM es la pantalla de issues que se repiten.
type RecurringVM struct {
	PS        ProjectSettingsVM
	Base      string
	List      []automations.Recurring
	Form      recurringForm
	Templates []issues.Template
	Blank     bool
	Labels    []string
	People    []string
	Types     []string
	Error     string
}

func recurringFull(vm RecurringVM) bool { return len(vm.List) >= automations.MaxRecurring }

func recurringPicked(vm RecurringVM, label string) bool {
	return slices.Contains(vm.Form.Labels, label)
}

func recurringToggle(r automations.Recurring) string {
	if r.Enabled {
		return "pausar"
	}
	return "encender"
}

func hourLabel(h int) string {
	s := strconv.Itoa(h)
	if h < 10 {
		s = "0" + s
	}
	return s + ":00 UTC"
}

// recurringDate dice la fecha entera y en UTC: una relativa («dentro de 3 días») no deja ver la zona.
func recurringDate(r automations.Recurring) string {
	t := r.NextAt.UTC()
	return automations.Weekdays[int(t.Weekday())] + " " + t.Format("02/01/2006 15:04") + " UTC"
}

func (s *Server) recurringFill(ctx context.Context, vm *RecurringVM, actor authz.Actor, ref ProjectRef) error {
	cp := convProject(ref)
	var err error
	if vm.List, err = s.automations.ListRecurring(ctx, actor, cp); err != nil {
		return err
	}
	cat := s.catalogFor(ctx, ref)
	vm.Templates, vm.Blank = cat.Templates, cat.BlankEnabled
	labels, err := s.labels.Effective(ctx, cp)
	if err != nil {
		return err
	}
	for _, l := range labels {
		vm.Labels = append(vm.Labels, l.Name)
	}
	people, err := s.issues.Candidates(ctx, cp)
	if err != nil {
		return err
	}
	for _, x := range people {
		vm.People = append(vm.People, x.Name)
	}
	types, err := s.issues.Types(ctx, ref.Org.ID)
	if err != nil {
		return err
	}
	for _, t := range types {
		vm.Types = append(vm.Types, t.Name)
	}
	return nil
}

func (s *Server) recurringRender(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User, status int, form recurringForm, problem string) {
	base, c, ok := s.settingsBase(w, r, ref, u, "automatizaciones", "Issues que se repiten")
	if !ok {
		return
	}
	vm := RecurringVM{PS: base, Base: ref.Base() + "/ajustes/issues-repetidos", Form: form, Error: problem}
	if err := s.recurringFill(r.Context(), &vm, c.Actor, ref); err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, "No se pudieron leer los issues que se repiten", "Es un fallo nuestro; inténtalo de nuevo.")
		return
	}
	s.render(w, r, status, recurringSettingsPage(vm))
}

func (s *Server) recurringPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	s.recurringRender(w, r, ref, u, http.StatusOK, defaultRecurringForm, "")
}

func (s *Server) recurringCreate(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	c, ok := s.projectCaller(w, r, &u)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		s.fail(w, r, http.StatusBadRequest, "No entendimos ese formulario", "Recarga la página e inténtalo otra vez.")
		return
	}
	v := r.PostForm
	f := recurringForm{Title: v.Get("titulo"), Body: v.Get("texto"), Template: v.Get("plantilla"), Assignees: v.Get("asignar"),
		Type: v.Get("tipo"), Labels: v["etiqueta"], Every: v.Get("cada"), Weekday: v.Get("dia_semana"), Day: v.Get("dia_mes"), Hour: v.Get("hora")}
	_, err := s.automations.CreateRecurring(automations.WithIP(r.Context(), c.IP), c.Actor, convProject(ref), f.input())
	// Lo que no vale vuelve con lo escrito: un texto largo no se pierde por un día mal puesto.
	if err != nil && automations.UserError(err) {
		s.recurringRender(w, r, ref, &u, http.StatusUnprocessableEntity, f, capitalize(err.Error())+".")
		return
	}
	s.finish(w, r, ref.Base()+"/ajustes/issues-repetidos", automationErr(err), "Guardado: jighub creará el issue en la próxima fecha.")
}

func (s *Server) recurringAction(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	c, ok := s.projectCaller(w, r, &u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	var msg string
	var changed bool
	ctx, cp := automations.WithIP(r.Context(), c.IP), convProject(ref)
	switch r.PathValue("accion") {
	case "pausar":
		if changed, err = s.automations.SetRecurringEnabled(ctx, c.Actor, cp, id, false); changed {
			msg = "Pausado."
		} else {
			msg = "Ya estaba apagado."
		}
	case "encender":
		if changed, err = s.automations.SetRecurringEnabled(ctx, c.Actor, cp, id, true); changed {
			msg = "Encendido a tu nombre."
		} else {
			msg = "Ya estaba encendido: no ha cambiado nada."
		}
	case "borrar":
		err, msg = s.automations.DeleteRecurring(ctx, c.Actor, cp, id), "Borrado. Los issues que creó se quedan."
	default:
		s.notFound(w, r)
		return
	}
	s.finish(w, r, ref.Base()+"/ajustes/issues-repetidos", automationErr(err), msg)
}
