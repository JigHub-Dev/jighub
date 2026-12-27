package vbase

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/automations"
	"jighub/internal/horario"
	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/textos"
)

// recurringForm es lo escrito en el formulario de una repetición, nueva o la que se cambia (ID).
type RecurringForm struct {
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

// number es el entero escrito, o -1 (que ninguna fecha admite).
func number(s string) int {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return -1
	}
	return n
}

func (f RecurringForm) Input() automations.RecurringInput {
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
func (f RecurringForm) Apply(in *automations.RecurringInput) {
	needs, maxOpen, plan := in.Needs, in.MaxOpen, in.Plan
	*in = f.Input()
	in.Plan = plan
	if in.Queue {
		in.Needs = needs
	}
	if f.Always {
		in.MaxOpen = maxOpen
	}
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
	Form      RecurringForm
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

func recurringSkipToggle(ctx context.Context, r automations.Recurring) (accion, rotulo string) {
	if r.SkipIfOpen {
		return "abrir-siempre", textos.IssuesIRepAbrirSiempre.T(ctx)
	}
	return "saltar", textos.IssuesIRepNoDuplicar.T(ctx)
}

func recurringToggleLabel(ctx context.Context, r automations.Recurring) string {
	if r.Enabled {
		return textos.IssuesIRepPausar.T(ctx)
	}
	return textos.IssuesIRepEncender.T(ctx)
}

// recurringOptions son los rótulos de las prioridades, tallas y niveles; el valor que se envía no cambia.
var recurringOptions = map[string]idioma.Texto{
	"normal":  textos.IssuesIRepNormal,
	"alta":    textos.IssuesIRepAlta,
	"baja":    textos.IssuesIRepBaja,
	"pequeña": textos.IssuesIRepPequena,
	"mediana": textos.IssuesIRepMediana,
	"grande":  textos.IssuesIRepGrande,
	"bajo":    textos.IssuesIRepBajo,
	"medio":   textos.IssuesIRepMedio,
	"alto":    textos.IssuesIRepAlto,
}

func recurringOption(ctx context.Context, value string) string { return recurringOptions[value].T(ctx) }

func hourLabel(h int) string {
	s := strconv.Itoa(h)
	if h < 10 {
		s = "0" + s
	}
	return s + ":00 UTC"
}

// recurringDate dice la fecha entera y en UTC: una relativa («dentro de 3 días») no deja ver la zona.
func recurringDate(ctx context.Context, r automations.Recurring) string {
	t := r.NextAt.UTC()
	when := t.Format("02/01/2006 15:04")
	if idioma.Actual(ctx) != idioma.ES {
		when = idioma.DiaHora(ctx, t)
	}
	return horario.DayName(ctx, t.Weekday()) + " " + when + " UTC"
}
