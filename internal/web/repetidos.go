package web

// Ajustes → Automatizaciones → Issues que se repiten (docs/diseno/issues-repetidos.md). Los permisos los comprueba
// internal/automations en cada operación; settingsBase ya pide `project.settings` para ver la pantalla.

import (
	"context"
	"net/http"
	"net/url"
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
		p.HandleFunc("GET /{org}/{proj}/ajustes/issues-repetidos/{id}/editar", s.project(s.recurringEditPage))
		p.HandleFunc("POST /{org}/{proj}/ajustes/issues-repetidos/{id}/editar", s.project(s.writer(authz.ProjectSettings, s.recurringEdit)))
		p.HandleFunc("POST /{org}/{proj}/ajustes/issues-repetidos/{id}/{accion}", s.project(s.writer(authz.ProjectSettings, s.recurringAction)))
	})
}

// recurringForm es lo escrito en el formulario de una repetición, nueva o la que se cambia (ID).
type recurringForm struct {
	ID                                     string
	Title, Body, Template, Assignees, Type string
	Labels                                 []string
	Every                                  string // dia | semana | quincena | mes
	Weekdays                               []string
	Day, Hour                              string
	Always                                 bool // abrirlo aunque el anterior siga abierto
	Queue                                  bool // meterlo en la cola de agentes
	Priority                               string
	Folders, Size, Level                   string // a quién le toca en la cola
}

var defaultRecurringForm = recurringForm{Every: "semana", Weekdays: []string{"1"}, Day: "1", Hour: "9"}

// number es el entero escrito, o -1 (que ninguna fecha admite).
func number(s string) int {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return -1
	}
	return n
}

func (f recurringForm) input() automations.RecurringInput {
	skip := !f.Always
	in := automations.RecurringInput{SkipIfOpen: &skip, Title: f.Title, Body: f.Body, Template: f.Template, Labels: f.Labels, Type: f.Type,
		Hour: number(f.Hour), Day: number(f.Day), Queue: f.Queue}
	for _, d := range f.Weekdays {
		in.Weekdays = append(in.Weekdays, number(d))
	}
	if f.Queue {
		in.Priority, in.Folders, in.Size, in.Level = f.Priority, issues.SplitList(f.Folders), f.Size, f.Level
	}
	switch f.Every {
	case "dia":
		in.Every = automations.EveryDay
	case "semana":
		in.Every = automations.EveryWeek
	case "quincena":
		in.Every, in.EveryWeeks = automations.EveryWeek, 2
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

// apply pone lo del formulario sobre lo que la repetición tiene hoy. Lo que el formulario no enseña (lo que pide saber, el
// tope de abiertas y las tareas de un plan) se queda.
func (f recurringForm) apply(in *automations.RecurringInput) {
	needs, maxOpen, plan := in.Needs, in.MaxOpen, in.Plan
	*in = f.input()
	in.Plan = plan
	if in.Queue {
		in.Needs = needs
	}
	if f.Always {
		in.MaxOpen = maxOpen
	}
}

// recurringFormOf rellena el formulario con la repetición que se va a cambiar.
func recurringFormOf(x automations.Recurring) recurringForm {
	f := defaultRecurringForm
	f.ID, f.Title, f.Body, f.Template, f.Type = x.ID.String(), x.Title, x.Body, x.Template, x.Type
	f.Assignees, f.Labels, f.Hour = strings.Join(x.Assignees, ", "), x.Labels, strconv.Itoa(x.Hour)
	f.Always, f.Queue = !x.SkipIfOpen, x.Queue
	switch x.Every {
	case automations.EveryDay:
		f.Every = "dia"
	case automations.EveryMonth:
		f.Every, f.Day = "mes", strconv.Itoa(x.Day)
	default:
		if x.EveryWeeks == 2 {
			f.Every = "quincena"
		}
		f.Weekdays = nil
		for _, d := range x.Weekdays {
			f.Weekdays = append(f.Weekdays, strconv.Itoa(d))
		}
	}
	if x.Queue {
		f.Priority, f.Folders = issues.PriorityLabel(x.Priority), strings.Join(x.Folders, ", ")
		f.Size, f.Level = issues.SizeLabel(x.Size), issues.LevelLabel(x.Level)
	}
	return f
}

// recurringPlanTasks son las tareas del plan de la que se está cambiando; 0 si no es un plan.
func recurringPlanTasks(vm RecurringVM) int {
	for _, x := range vm.List {
		if x.ID.String() == vm.Form.ID {
			return len(x.Plan)
		}
	}
	return 0
}

// recurringLostTemplate: la que se cambia nombra una plantilla que el proyecto ya no tiene.
func recurringLostTemplate(vm RecurringVM) bool {
	_, found := issues.FindTemplate(vm.Templates, vm.Form.Template)
	return vm.Form.Template != "" && !found
}

func recurringDay(vm RecurringVM, d int) bool {
	return slices.Contains(vm.Form.Weekdays, strconv.Itoa(d))
}

func recurringFormAction(vm RecurringVM) string {
	if vm.Form.ID == "" {
		return vm.Base
	}
	return vm.Base + "/" + vm.Form.ID + "/editar"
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

func recurringSkipToggle(r automations.Recurring) (accion, rotulo string) {
	if r.SkipIfOpen {
		return "abrir-siempre", "Abrir siempre"
	}
	return "saltar", "No duplicar"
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
	f := recurringPosted(r.PostForm)
	_, err := s.automations.CreateRecurring(automations.WithIP(r.Context(), c.IP), c.Actor, convProject(ref), f.input())
	// Lo que no vale vuelve con lo escrito: un texto largo no se pierde por un día mal puesto.
	if err != nil && automations.UserError(err) {
		s.recurringRender(w, r, ref, &u, http.StatusUnprocessableEntity, f, capitalize(err.Error())+".")
		return
	}
	s.finish(w, r, ref.Base()+"/ajustes/issues-repetidos", automationErr(err), "Guardado: jighub creará el issue en la próxima fecha.")
}

func recurringPosted(v url.Values) recurringForm {
	return recurringForm{Title: v.Get("titulo"), Body: v.Get("texto"), Template: v.Get("plantilla"), Assignees: v.Get("asignar"),
		Type: v.Get("tipo"), Labels: v["etiqueta"], Every: v.Get("cada"), Weekdays: v["dia_semana"], Day: v.Get("dia_mes"), Hour: v.Get("hora"),
		Always: v.Get("siempre") != "", Queue: v.Get("cola") != "", Priority: v.Get("prioridad"),
		Folders: v.Get("carpetas"), Size: v.Get("talla"), Level: v.Get("nivel")}
}

func (s *Server) recurringEditPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok {
		return
	}
	list, err := s.automations.ListRecurring(r.Context(), c.Actor, convProject(ref))
	if err != nil {
		s.finish(w, r, ref.Base()+"/ajustes/issues-repetidos", automationErr(err), "")
		return
	}
	for _, x := range list {
		if x.ID.String() == r.PathValue("id") {
			s.recurringRender(w, r, ref, u, http.StatusOK, recurringFormOf(x), "")
			return
		}
	}
	s.notFound(w, r)
}

func (s *Server) recurringEdit(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	c, ok := s.projectCaller(w, r, &u)
	if !ok {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	// Como al crear: el texto de una repetición no cabe en el tope de los formularios de botones.
	if err := r.ParseForm(); err != nil {
		s.fail(w, r, http.StatusBadRequest, "No entendimos ese formulario", "Recarga la página e inténtalo otra vez.")
		return
	}
	f := recurringPosted(r.PostForm)
	f.ID = id.String()
	_, err = s.automations.EditRecurring(automations.WithIP(r.Context(), c.IP), c.Actor, convProject(ref), id, f.apply)
	if err != nil && automations.UserError(err) {
		s.recurringRender(w, r, ref, &u, http.StatusUnprocessableEntity, f, capitalize(err.Error())+".")
		return
	}
	s.finish(w, r, ref.Base()+"/ajustes/issues-repetidos", automationErr(err), "Cambiado. Queda a tu nombre.")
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
	case "saltar":
		msg = "Desde ahora no abre otro mientras el anterior siga abierto."
		_, err = s.automations.SetRecurringSkipIfOpen(ctx, c.Actor, cp, id, true)
	case "abrir-siempre":
		msg = "Desde ahora abre uno en cada fecha."
		_, err = s.automations.SetRecurringSkipIfOpen(ctx, c.Actor, cp, id, false)
	case "borrar":
		err, msg = s.automations.DeleteRecurring(ctx, c.Actor, cp, id), "Borrado. Los issues que creó se quedan."
	default:
		s.notFound(w, r)
		return
	}
	s.finish(w, r, ref.Base()+"/ajustes/issues-repetidos", automationErr(err), msg)
}
