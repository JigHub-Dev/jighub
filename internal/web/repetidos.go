package web

// Ajustes → Automatizaciones → Issues que se repiten (docs/diseno/issues-repetidos.md). Los permisos los comprueba
// internal/automations en cada operación; settingsBase ya pide `project.settings` para ver la pantalla.

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/automations"
	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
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

var defaultRecurringForm = vbase.RecurringForm{Every: "semana", Weekdays: []string{"1"}, Day: "1", Hour: "9"}

// recurringFormOf rellena el formulario con la repetición que se va a cambiar.
func recurringFormOf(x automations.Recurring) vbase.RecurringForm {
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

func (s *Server) recurringFill(ctx context.Context, vm *vbase.RecurringVM, actor authz.Actor, ref vbase.ProjectRef) error {
	cp := convProject(ref)
	var err error
	if vm.List, err = s.automations.ListRecurring(ctx, actor, cp); err != nil {
		return err
	}
	// Las mismas que verá la regla al abrir el issue (wireAutomations), no las de quien mira.
	cat, err := s.automations.Templates(ctx, ref.Project)
	if err != nil {
		cat = issues.DefaultCatalog()
	}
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

func (s *Server) recurringRender(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User, status int, form vbase.RecurringForm, problem string) {
	base, c, ok := s.settingsBase(w, r, ref, u, "repetidos", textos.IssuesIRepTitulo.T(r.Context()))
	if !ok {
		return
	}
	vm := vbase.RecurringVM{PS: base, Base: ref.Base() + "/ajustes/issues-repetidos", Form: form, Error: problem}
	if err := s.recurringFill(r.Context(), &vm, c.Actor, ref); err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, textos.IssuesIRepNoLeer.T(r.Context()), textos.IssuesIFalloNuestro.T(r.Context()))
		return
	}
	s.render(w, r, status, vbase.RecurringSettingsPage(vm))
}

func (s *Server) recurringPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	s.recurringRender(w, r, ref, u, http.StatusOK, defaultRecurringForm, "")
}

func (s *Server) recurringCreate(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	c, ok := s.projectCaller(w, r, &u)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		s.fail(w, r, http.StatusBadRequest, textos.IssuesIRepFormulario.T(r.Context()), textos.IssuesIRepRecarga.T(r.Context()))
		return
	}
	f := recurringPosted(r.PostForm)
	_, err := s.automations.CreateRecurring(automations.WithIP(r.Context(), c.IP), c.Actor, convProject(ref), f.Input())
	// Lo que no vale vuelve con lo escrito: un texto largo no se pierde por un día mal puesto.
	if err != nil && automations.UserError(err) {
		s.recurringRender(w, r, ref, &u, http.StatusUnprocessableEntity, f, vbase.Capitalize(idioma.Mensaje(r.Context(), err))+".")
		return
	}
	s.finish(w, r, ref.Base()+"/ajustes/issues-repetidos", automationErr(err), textos.IssuesIRepGuardado.T(r.Context()))
}

func recurringPosted(v url.Values) vbase.RecurringForm {
	return vbase.RecurringForm{Title: v.Get("titulo"), Body: v.Get("texto"), Template: v.Get("plantilla"), Assignees: v.Get("asignar"),
		Type: v.Get("tipo"), Labels: v["etiqueta"], Every: v.Get("cada"), Weekdays: v["dia_semana"], Day: v.Get("dia_mes"), Hour: v.Get("hora"),
		Always: v.Get("siempre") != "", Queue: v.Get("cola") != "", Priority: v.Get("prioridad"),
		Folders: v.Get("carpetas"), Size: v.Get("talla"), Level: v.Get("nivel")}
}

func (s *Server) recurringEditPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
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

func (s *Server) recurringEdit(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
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
		s.fail(w, r, http.StatusBadRequest, textos.IssuesIRepFormulario.T(r.Context()), textos.IssuesIRepRecarga.T(r.Context()))
		return
	}
	f := recurringPosted(r.PostForm)
	f.ID = id.String()
	_, err = s.automations.EditRecurring(automations.WithIP(r.Context(), c.IP), c.Actor, convProject(ref), id, f.Apply)
	if err != nil && automations.UserError(err) {
		s.recurringRender(w, r, ref, &u, http.StatusUnprocessableEntity, f, vbase.Capitalize(idioma.Mensaje(r.Context(), err))+".")
		return
	}
	s.finish(w, r, ref.Base()+"/ajustes/issues-repetidos", automationErr(err), textos.IssuesIRepCambiado.T(r.Context()))
}

func (s *Server) recurringAction(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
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
			msg = textos.IssuesIRepYaPausado.T(r.Context())
		} else {
			msg = textos.IssuesIRepYaApagado.T(r.Context())
		}
	case "encender":
		if changed, err = s.automations.SetRecurringEnabled(ctx, c.Actor, cp, id, true); changed {
			msg = textos.IssuesIRepEncendido.T(r.Context())
		} else {
			msg = textos.IssuesIRepYaEncendido.T(r.Context())
		}
	case "saltar":
		msg = textos.IssuesIRepDesdeSaltar.T(r.Context())
		_, err = s.automations.SetRecurringSkipIfOpen(ctx, c.Actor, cp, id, true)
	case "abrir-siempre":
		msg = textos.IssuesIRepDesdeSiempre.T(r.Context())
		_, err = s.automations.SetRecurringSkipIfOpen(ctx, c.Actor, cp, id, false)
	case "borrar":
		err, msg = s.automations.DeleteRecurring(ctx, c.Actor, cp, id), textos.IssuesIRepBorrado.T(r.Context())
	default:
		s.notFound(w, r)
		return
	}
	s.finish(w, r, ref.Base()+"/ajustes/issues-repetidos", automationErr(err), msg)
}
