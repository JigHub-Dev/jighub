package web

// Ajustes → Automatizaciones (docs/diseno/AUTOMATIZACIONES.md). Los permisos los comprueba internal/automations en cada
// operación; settingsBase ya pide `project.settings` para ver la pantalla.

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/automations"
	"jighub/internal/issues"
	"jighub/internal/store"
)

// maxFormBoards acota las consultas de campos al pintar el formulario de «mover».
const maxFormBoards = 30

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, _, p *http.ServeMux) {
		p.HandleFunc("GET /{org}/{proj}/ajustes/automatizaciones", s.project(s.automationsPage))
		p.HandleFunc("POST /{org}/{proj}/ajustes/automatizaciones", s.project(s.writer(authz.ProjectSettings, s.automationCreate)))
		p.HandleFunc("POST /{org}/{proj}/ajustes/automatizaciones/{id}/{accion}", s.project(s.writer(authz.ProjectSettings, s.automationAction)))
	})
}

// wireAutomations crea el servicio y lo conecta a la API. Va después de wireBoards, que crea el de tableros.
func (s *Server) wireAutomations() {
	s.automations = automations.New(s.pool, s.q, s.authz, s.issues, s.labels, s.boards.svc, s.conv)
	s.automations.Catalog = func(ctx context.Context, p store.Project) (issues.Catalog, error) {
		return issues.LoadCatalog(ctx, s.jd, p)
	}
	s.api.SetAutomations(api.AutomationTools{Automations: s.automations})
}

// Automations es el servicio de automatizaciones; la cola lo aplica cada minuto.
func (s *Server) Automations() *automations.Service { return s.automations }

// autoForm es lo escrito en el formulario de una regla nueva.
type autoForm struct {
	Kind     string // asignar | mover | etiquetar | archivar | avisar
	When     string // disparador de asignar, mover y etiquetar; vacío: al etiquetar
	AddLabel string // etiquetar: la etiqueta que pone
	Label    string
	Assignee string
	Days     string
	Board    string
	Column   string // «tablero|campo|opción»
}

func autoFormFrom(v url.Values) autoForm {
	return autoForm{Kind: v.Get("nueva"), Label: v.Get("etiqueta"), Assignee: strings.TrimSpace(v.Get("asignar")),
		Days: strings.TrimSpace(v.Get("dias")), Board: v.Get("tablero"), Column: v.Get("columna"),
		When: v.Get("cuando"), AddLabel: v.Get("poner")}
}

// autoWhens son los disparadores que se eligen en el formulario de asignar, mover y etiquetar.
var autoWhens = []struct{ Key, Text string }{
	{automations.TriggerLabeled, "Le ponen una etiqueta"},
	{automations.TriggerOpened, "Se abre"},
	{automations.TriggerFixed, "Entra un cambio que lo arregla"},
	{automations.TriggerClosed, "Se cierra"},
}

func (f autoForm) trigger() string {
	if f.When == "" {
		return automations.TriggerLabeled
	}
	return f.When
}

// picksWhen dice si esa clase de regla deja elegir el disparador.
func (f autoForm) picksWhen() bool {
	return f.Kind == "asignar" || f.Kind == "mover" || f.Kind == "etiquetar"
}

func (f autoForm) input() automations.Input {
	switch f.Kind {
	case "asignar":
		return automations.Input{Trigger: f.trigger(), Action: automations.ActionAssign, Label: f.Label, Assignee: f.Assignee}
	case "etiquetar":
		return automations.Input{Trigger: f.trigger(), Action: automations.ActionLabel, Label: f.Label, AddLabel: f.AddLabel}
	case "mover":
		in := automations.Input{Trigger: f.trigger(), Action: automations.ActionMove, Label: f.Label}
		if parts := strings.Split(f.Column, "|"); len(parts) == 3 {
			in.Board, _ = strconv.Atoi(parts[0])
			in.Field, in.Option = parts[1], parts[2]
		}
		return in
	case "archivar":
		n, _ := strconv.Atoi(f.Board)
		return automations.Input{Trigger: automations.TriggerClosed, Action: automations.ActionArchive, Board: n}
	case "avisar":
		n, _ := strconv.Atoi(f.Days)
		return automations.Input{Trigger: automations.TriggerStale, Action: automations.ActionNotify, Days: n}
	}
	return automations.Input{}
}

// autoKinds son las clases de regla, en el orden en que se ofrecen.
var autoKinds = []struct{ Key, Title, Text string }{
	{"asignar", "Asignar", "Cuando un issue se abre, se etiqueta, se arregla o se cierra, asignarlo a una persona o un agente."},
	{"mover", "Mover en el tablero", "Cuando un issue se abre, se etiqueta, se arregla o se cierra, ponerlo en una columna."},
	{"etiquetar", "Etiquetar", "Cuando un issue se abre, se etiqueta, se arregla o se cierra, ponerle una etiqueta."},
	{"archivar", "Archivar al cerrar", "Cuando se cierra un issue, sacarlo de las vistas de un tablero."},
	{"avisar", "Avisar de lo parado", "Cuando un issue lleva días sin actividad, avisar a sus asignados."},
}

func autoKindTitle(k string) string {
	for _, x := range autoKinds {
		if x.Key == k {
			return x.Title
		}
	}
	return ""
}

type autoBoard struct {
	Number  int
	Title   string
	Columns []autoColumn
}

type autoColumn struct{ Value, Label string }

type autoRunRow struct {
	Run  automations.Run
	Rule string
	Href string
}

// AutomationsVM es la pantalla de automatizaciones de un proyecto.
type AutomationsVM struct {
	PS        ProjectSettingsVM
	Base      string
	Rules     []automations.Rule
	Runs      []autoRunRow
	Form      autoForm
	Labels    []string
	People    []string
	Boards    []autoBoard
	CanBoards bool
	Preview   *automations.Preview
	Error     string
}

func autoRuleFull(vm AutomationsVM) bool { return len(vm.Rules) >= automations.MaxRules }

func autoToggle(r automations.Rule) string {
	if r.Enabled {
		return "pausar"
	}
	return "encender"
}

// autoButtonName distingue para un lector de pantalla los botones que se repiten en cada regla.
func autoButtonName(verb string, r automations.Rule) string {
	return verb + ": cuando " + r.When() + ". " + autoSentence(r)
}

// autoPreviewVariant deja una sola acción principal: con la vista previa a la vista, la principal es «Crear regla».
func autoPreviewVariant(vm AutomationsVM) string {
	if vm.Preview != nil {
		return "secundario"
	}
	return "primario"
}

// autoSentence es la acción como frase aparte.
func autoSentence(r automations.Rule) string { return capitalize(r.Then()) + "." }

func autoResult(run automations.Run) string {
	switch run.Result {
	case "done":
		return "Hecho"
	case "pending":
		return "Sin terminar"
	}
	if why := automations.ReasonText(run.Code); why != "" {
		return "No se pudo. " + why
	}
	return "No se pudo: el issue ya no está."
}

// autoPreviewText explica a qué afecta la regla antes de guardarla.
func autoPreviewText(p automations.Preview) string {
	n := strconv.Itoa(p.Total)
	if p.Capped {
		n = "más de " + n
	}
	issues := "issues"
	if p.Total == 1 {
		issues = "issue"
	}
	switch p.Rule.Trigger {
	case automations.TriggerLabeled:
		const desde = " actúa con las etiquetas que se pongan desde que la guardes."
		switch p.Total {
		case 0:
			return "Hoy no hay issues abiertos con esa etiqueta. La regla" + desde
		case 1:
			return "Hoy coincide 1 issue abierto con esa etiqueta. La regla no lo toca:" + desde
		}
		return "Hoy coinciden " + n + " " + issues + " abiertos con esa etiqueta. La regla no los toca:" + desde
	case automations.TriggerOpened:
		return "Abiertos en los últimos 30 días: " + n + " " + issues + ". La regla solo cuenta los que se abran desde que la guardes."
	case automations.TriggerFixed:
		return "Arreglados en los últimos 30 días: " + n + " " + issues + ". La regla solo cuenta los arreglos que entren desde que la guardes."
	case automations.TriggerClosed:
		where := ""
		if p.Rule.Action == automations.ActionArchive {
			where = " y todavía en ese tablero"
		}
		return "Cerrados en los últimos 30 días" + where + ": " + n + " " + issues + ". La regla solo cuenta los cierres desde que la guardes."
	}
	cuales := "también de estos"
	switch p.Total {
	case 0:
		cuales = "de los que lleguen a ese plazo"
	case 1:
		cuales = "también de ese"
	}
	return "Parados hoy: " + n + " " + issues + ". Al guardarla avisará " + cuales + ", hasta " + strconv.Itoa(automations.StaleHourly) + " por hora."
}

func (s *Server) automationsPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	base, c, ok := s.settingsBase(w, r, ref, u, "automatizaciones", "Automatizaciones")
	if !ok {
		return
	}
	ctx := r.Context()
	vm := AutomationsVM{PS: base, Base: ref.Base() + "/ajustes/automatizaciones", Form: autoFormFrom(r.URL.Query())}
	if err := s.automationsFill(ctx, &vm, c.Actor, ref); err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No se pudieron leer las automatizaciones", "Es un fallo nuestro; inténtalo de nuevo.")
		return
	}
	if r.URL.Query().Get("ver") == "1" && autoKindTitle(vm.Form.Kind) != "" {
		p, err := s.automations.Preview(ctx, c.Actor, convProject(ref), vm.Form.input())
		switch {
		case automations.UserError(err):
			vm.Error = capitalize(err.Error()) + "."
		case err != nil:
			s.fail(w, r, http.StatusInternalServerError, "No se pudo calcular a qué afecta", "Es un fallo nuestro; inténtalo de nuevo.")
			return
		default:
			vm.Preview = &p
		}
	}
	s.render(w, r, http.StatusOK, automationsSettingsPage(vm))
}

func (s *Server) automationsFill(ctx context.Context, vm *AutomationsVM, actor authz.Actor, ref ProjectRef) error {
	cp := convProject(ref)
	var err error
	if vm.Rules, err = s.automations.List(ctx, actor, cp); err != nil {
		return err
	}
	runs, err := s.automations.Runs(ctx, actor, cp, 50)
	if err != nil {
		return err
	}
	names := map[uuid.UUID]string{}
	for _, x := range vm.Rules {
		names[x.ID] = "Cuando " + x.When() + ", " + x.Then()
	}
	for _, x := range runs {
		rule := names[x.Rule]
		if x.Rule == uuid.Nil {
			rule = "Regla borrada"
		}
		vm.Runs = append(vm.Runs, autoRunRow{Run: x, Rule: rule, Href: ref.Base() + "/issues/" + strconv.Itoa(x.Issue)})
	}
	vm.CanBoards = s.boardAccess().CanEdit(ctx, actor, ref.Org.ID)

	switch vm.Form.Kind {
	case "asignar", "mover", "etiquetar":
		list, err := s.labels.Effective(ctx, cp)
		if err != nil {
			return err
		}
		for _, l := range list {
			vm.Labels = append(vm.Labels, l.Name)
		}
	case "avisar":
		if vm.Form.Days == "" {
			vm.Form.Days = "14"
		}
	}
	if vm.Form.Kind == "asignar" {
		list, err := s.issues.Candidates(ctx, cp)
		if err != nil {
			return err
		}
		for _, x := range list {
			vm.People = append(vm.People, x.Name)
		}
	}
	if vm.CanBoards && (vm.Form.Kind == "mover" || vm.Form.Kind == "archivar") {
		all, err := s.boards.svc.List(ctx, ref.Org.ID, func(uuid.UUID) bool { return false })
		if err != nil {
			return err
		}
		for _, b := range all {
			if b.Closed() || len(vm.Boards) == maxFormBoards {
				continue
			}
			item := autoBoard{Number: b.Number, Title: b.Title}
			if vm.Form.Kind == "mover" {
				fields, err := s.boards.svc.Fields(ctx, b)
				if err != nil {
					return err
				}
				for _, f := range fields {
					if f.Kind != "select" {
						continue
					}
					for _, o := range f.Options {
						item.Columns = append(item.Columns, autoColumn{Value: strconv.Itoa(b.Number) + "|" + f.ID.String() + "|" + o.ID.String(), Label: f.Name + ": " + o.Name})
					}
				}
			}
			vm.Boards = append(vm.Boards, item)
		}
	}
	return nil
}

func (s *Server) automationCreate(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	c, ok := s.projectCaller(w, r, &u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	f := autoFormFrom(r.PostForm)
	_, err := s.automations.Create(automations.WithIP(r.Context(), c.IP), c.Actor, convProject(ref), f.input())
	s.finish(w, r, ref.Base()+"/ajustes/automatizaciones", automationErr(err), "Regla creada: jighub la aplica a partir de ahora.")
}

func (s *Server) automationAction(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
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
		if changed, err = s.automations.SetEnabled(ctx, c.Actor, cp, id, false); changed {
			msg = "Regla pausada."
		} else {
			msg = "La regla ya estaba apagada."
		}
	case "encender":
		if changed, err = s.automations.SetEnabled(ctx, c.Actor, cp, id, true); changed {
			msg = "Regla encendida a tu nombre."
		} else {
			msg = "La regla ya estaba encendida: no ha cambiado nada."
		}
	case "borrar":
		err, msg = s.automations.Delete(ctx, c.Actor, cp, id), "Regla borrada."
	default:
		s.notFound(w, r)
		return
	}
	s.finish(w, r, ref.Base()+"/ajustes/automatizaciones", automationErr(err), msg)
}

// automationErr deja que finish enseñe los errores que puede leer quien pidió la regla.
func automationErr(err error) error {
	if automations.UserError(err) {
		return errString(capitalize(err.Error()) + ".")
	}
	return err
}
