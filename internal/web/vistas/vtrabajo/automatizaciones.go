package vtrabajo

import (
	"context"
	"jighub/internal/automations"
	"jighub/internal/idioma"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"strconv"
)

// autoForm es lo escrito en el formulario de una regla nueva.
type AutoForm struct {
	Kind     string // asignar | etiquetar | avisar | encolar | plazo | soltar
	When     string // disparador de asignar y etiquetar; vacío: al etiquetar
	AddLabel string // etiquetar: la etiqueta que pone
	Label    string
	Assignee string
	Days     string
	Priority string // encolar: alta | normal | baja
}

// autoWhens son los disparadores que se eligen en el formulario de asignar y etiquetar.
var autoWhens = []struct {
	Key  string
	Text idioma.Texto
}{
	{automations.TriggerLabeled, textos.IssuesTWhenLabeled},
	{automations.TriggerOpened, textos.IssuesTWhenOpened},
	{automations.TriggerFixed, textos.IssuesTWhenFixed},
	{automations.TriggerClosed, textos.IssuesTWhenClosed},
}

func (f AutoForm) trigger() string {
	if f.When == "" {
		return automations.TriggerLabeled
	}
	return f.When
}

// picksWhen dice si esa clase de regla deja elegir el disparador.
func (f AutoForm) picksWhen() bool {
	return f.Kind == "asignar" || f.Kind == "etiquetar"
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
var autoKinds = []struct {
	Key         string
	Title, Text idioma.Texto
}{
	{"asignar", textos.IssuesTKindAssign, textos.IssuesTKindAssignHelp},
	{"etiquetar", textos.IssuesTKindAddLabel, textos.IssuesTKindAddLabelHelp},
	{"avisar", textos.IssuesTKindNotify, textos.IssuesTKindNotifyHelp},
	{"soltar", textos.IssuesTKindUnassign, textos.IssuesTKindUnassignHelp},
	{"encolar", textos.IssuesTKindQueue, textos.IssuesTKindQueueHelp},
	{"plazo", textos.IssuesTKindDue, textos.IssuesTKindDueHelp},
}

func AutoKindTitle(ctx context.Context, k string) string {
	for _, x := range autoKinds {
		if x.Key == k {
			return x.Title.T(ctx)
		}
	}
	return ""
}

type AutoRunRow struct {
	Run  automations.Run
	Rule string
	Href string
}

// AutomationsVM es la pantalla de automatizaciones de un proyecto.
type AutomationsVM struct {
	PS      vbase.ProjectSettingsVM
	Base    string
	Rules   []automations.Rule
	Runs    []AutoRunRow
	Form    AutoForm
	Labels  []string
	People  []string
	Preview *automations.Preview
	Error   string
}

func autoRuleFull(vm AutomationsVM) bool { return len(vm.Rules) >= automations.MaxRules }

func autoToggle(r automations.Rule) string {
	if r.Enabled {
		return "pausar"
	}
	return "encender"
}

// autoToggleLabel es el texto del botón que enciende o pausa la regla.
func autoToggleLabel(ctx context.Context, r automations.Rule) string {
	if r.Enabled {
		return textos.IssuesTPause.T(ctx)
	}
	return textos.IssuesTTurnOnRule.T(ctx)
}

// autoButtonName distingue para un lector de pantalla los botones que se repiten en cada regla.
func autoButtonName(ctx context.Context, verb string, r automations.Rule) string {
	return textos.IssuesTButtonName.T(ctx, verb, r.WhenIn(ctx), autoSentence(ctx, r))
}

// autoPreviewVariant deja una sola acción principal: con la vista previa a la vista, la principal es «Crear regla».
func autoPreviewVariant(vm AutomationsVM) string {
	if vm.Preview != nil {
		return "secundario"
	}
	return "primario"
}

// autoSentence es la acción como frase aparte.
func autoSentence(ctx context.Context, r automations.Rule) string {
	return vbase.Capitalize(r.ThenIn(ctx)) + "."
}

func autoResult(ctx context.Context, run automations.Run) string {
	switch run.Result {
	case "done":
		return textos.IssuesTRunDone.T(ctx)
	case "pending":
		return textos.IssuesTRunPending.T(ctx)
	}
	if why := automations.ReasonTextIn(ctx, run.Code); why != "" {
		return textos.IssuesTRunFailed.T(ctx, why)
	}
	return textos.IssuesTRunGone.T(ctx)
}

// autoPreviewText explica a qué afecta la regla antes de guardarla.
func autoPreviewText(ctx context.Context, p automations.Preview) string {
	n := strconv.Itoa(p.Total)
	if p.Capped {
		n = textos.IssuesTMoreThan.T(ctx, n)
	}
	issues := "issues"
	if p.Total == 1 {
		issues = "issue"
	}
	switch p.Rule.Trigger {
	case automations.TriggerLabeled:
		switch p.Total {
		case 0:
			return textos.IssuesTPrevLabeledNone.T(ctx)
		case 1:
			return textos.IssuesTPrevLabeledOne.T(ctx)
		}
		return textos.IssuesTPrevLabeledMany.T(ctx, n, issues)
	case automations.TriggerOpened:
		return textos.IssuesTPrevOpened.T(ctx, n, issues)
	case automations.TriggerFixed:
		return textos.IssuesTPrevFixed.T(ctx, n, issues)
	case automations.TriggerClosed:
		return textos.IssuesTPrevClosed.T(ctx, n, issues)
	}
	if p.Rule.Action == automations.ActionUnassign {
		text := textos.IssuesTPrevUnassign
		switch p.Total {
		case 0:
			text = textos.IssuesTPrevUnassignNone
		case 1:
			text = textos.IssuesTPrevUnassignOne
		}
		return text.T(ctx, n, issues, automations.StaleHourly)
	}
	text := textos.IssuesTPrevNotify
	switch p.Total {
	case 0:
		text = textos.IssuesTPrevNotifyNone
	case 1:
		text = textos.IssuesTPrevNotifyOne
	}
	return text.T(ctx, n, issues, automations.StaleHourly)
}
