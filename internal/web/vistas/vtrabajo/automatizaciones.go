package vtrabajo

import (
	"jighub/internal/automations"
	"jighub/internal/web/vistas/vbase"
	"strconv"
	"strings"
)

// autoForm es lo escrito en el formulario de una regla nueva.
type AutoForm struct {
	Kind     string // asignar | mover | etiquetar | archivar | avisar | encolar | plazo | soltar
	When     string // disparador de asignar, mover y etiquetar; vacío: al etiquetar
	AddLabel string // etiquetar: la etiqueta que pone
	Label    string
	Assignee string
	Days     string
	Board    string
	Column   string // «tablero|campo|opción»
	Priority string // encolar: alta | normal | baja
}

// autoWhens son los disparadores que se eligen en el formulario de asignar, mover y etiquetar.
var autoWhens = []struct{ Key, Text string }{
	{automations.TriggerLabeled, "Le ponen una etiqueta"},
	{automations.TriggerOpened, "Se abre"},
	{automations.TriggerFixed, "Entra un cambio que lo arregla"},
	{automations.TriggerClosed, "Se cierra"},
}

func (f AutoForm) trigger() string {
	if f.When == "" {
		return automations.TriggerLabeled
	}
	return f.When
}

// picksWhen dice si esa clase de regla deja elegir el disparador.
func (f AutoForm) picksWhen() bool {
	return f.Kind == "asignar" || f.Kind == "mover" || f.Kind == "etiquetar"
}

func (f AutoForm) Input() automations.Input {
	switch f.Kind {
	case "plazo":
		n, _ := strconv.Atoi(f.Days)
		return automations.Input{Trigger: f.trigger(), Action: automations.ActionDue, Label: f.Label, Days: n}
	case "encolar":
		return automations.Input{Trigger: automations.TriggerLabeled, Action: automations.ActionQueue, Label: f.Label, Priority: f.Priority}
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
	case "soltar":
		n, _ := strconv.Atoi(f.Days)
		return automations.Input{Trigger: automations.TriggerStale, Action: automations.ActionUnassign, Days: n}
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
	{"soltar", "Soltar lo parado", "Cuando un issue lleva días sin actividad, quitar a los agentes asignados para que otro lo tome."},
	{"encolar", "Dar a los agentes", "Cuando una persona le pone una etiqueta, ponerlo en la cola de agentes."},
	{"plazo", "Poner plazo", "Cuando un issue se abre o se etiqueta, ponerle fecha límite a unos días."},
}

func AutoKindTitle(k string) string {
	for _, x := range autoKinds {
		if x.Key == k {
			return x.Title
		}
	}
	return ""
}

type AutoBoard struct {
	Number  int
	Title   string
	Columns []AutoColumn
}

type AutoColumn struct{ Value, Label string }

type AutoRunRow struct {
	Run  automations.Run
	Rule string
	Href string
}

// AutomationsVM es la pantalla de automatizaciones de un proyecto.
type AutomationsVM struct {
	PS        vbase.ProjectSettingsVM
	Base      string
	Rules     []automations.Rule
	Runs      []AutoRunRow
	Form      AutoForm
	Labels    []string
	People    []string
	Boards    []AutoBoard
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
func autoSentence(r automations.Rule) string { return vbase.Capitalize(r.Then()) + "." }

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
	if p.Rule.Action == automations.ActionUnassign {
		donde := "también en estos"
		switch p.Total {
		case 0:
			donde = "en los que lleguen a ese plazo"
		case 1:
			donde = "también en ese"
		}
		return "Parados hoy con un agente asignado: " + n + " " + issues + ". Al guardarla lo quitará " + donde + ", hasta " + strconv.Itoa(automations.StaleHourly) + " por hora."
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
