package mcpsrv

// Los ajustes de revisión de las propuestas: GET y PUT …/proposals/settings, con sus permisos. Un agente puede endurecerlos, no
// relajarlos: lo niega la API.

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type reviewSettingsInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
}

type setReviewSettingsInput struct {
	Project       string  `json:"project" jsonschema:"org/proyecto"`
	Required      *bool   `json:"required,omitempty" jsonschema:"pedir visto bueno para unir"`
	Min           *int    `json:"min,omitempty" jsonschema:"cuántos vistos buenos, de 1 a 6"`
	DismissOnPush *bool   `json:"dismiss_on_push,omitempty" jsonschema:"el visto bueno cae al entrar una versión nueva"`
	AskOwners     *bool   `json:"ask_owners,omitempty" jsonschema:"pedir sola la revisión a los responsables de CODEOWNERS; solo lo cambia una persona"`
	LabelRules    *string `json:"label_rules,omitempty" jsonschema:"etiquetas por ruta, «patrón = etiqueta» por línea; vacío las quita; solo una persona"`
	ReminderDays  *int    `json:"reminder_days,omitempty" jsonschema:"recordar la revisión pendiente tras estos días sin actividad (1 a 90; 0 lo apaga); solo lo cambia una persona"`
	Resolved      *bool   `json:"require_resolved,omitempty" jsonschema:"no unir con conversaciones por línea sin resolver; un agente puede encenderlo, no apagarlo"`
	StaleEnabled  *bool   `json:"stale_enabled,omitempty" jsonschema:"avisar y cerrar las propuestas sin movimiento; solo lo cambia una persona"`
	StaleDays     *int    `json:"stale_days,omitempty" jsonschema:"días sin actividad antes del aviso (7 a 365); solo lo cambia una persona"`
	StaleClose    *int    `json:"stale_close_days,omitempty" jsonschema:"días más, tras el aviso, antes de cerrarla (1 a 365); solo lo cambia una persona"`
}

func registerReviewSettings(srv *mcp.Server, s *session) {
	add(srv, "get_review_settings", "Ajustes de revisión", "Reglas de revisión para unir propuestas y cierre de las inactivas. Pide project.settings.", true, s.getReviewSettings)
	add(srv, "set_review_settings", "Cambiar los ajustes de revisión", "Cambia solo lo que mandes. Un agente puede encenderlos y subir el número, no apagarlos ni bajarlo. Pide project.settings.", false, s.setReviewSettings)
}

type reviewSettingsOut struct {
	Required bool   `json:"review_required"`
	Dismiss  bool   `json:"review_dismiss_on_push"`
	Min      int    `json:"review_min"`
	Owners   bool   `json:"review_ask_owners"`
	Labels   string `json:"label_rules"`
	Reminder int    `json:"review_reminder_days"`
	Resolved bool   `json:"require_resolved"`
	Stale    bool   `json:"stale_enabled"`
	Days     int    `json:"stale_days"`
	Close    int    `json:"stale_close_days"`
}

func (o reviewSettingsOut) say() string {
	out := "Unir no pide visto bueno."
	switch {
	case o.Required && o.Min > 1:
		out = fmt.Sprintf("Unir pide %d vistos buenos.", o.Min)
	case o.Required:
		out = "Unir pide un visto bueno."
	}
	if o.Dismiss {
		out += " El visto bueno cae al entrar una versión nueva."
	}
	if o.Owners {
		out += " Se pide sola la revisión a los responsables de CODEOWNERS."
	}
	if o.Labels != "" {
		out += "\nEtiquetas por ruta:\n" + o.Labels
	}
	if o.Reminder > 0 {
		out += fmt.Sprintf("\nA quien tiene pendiente revisar se le recuerda tras %d días sin actividad.", o.Reminder)
	}
	if o.Resolved {
		out += "\nUnir pide las conversaciones resueltas."
	}
	if o.Stale {
		out += fmt.Sprintf("\nUna propuesta sin movimiento se avisa a los %d días y se cierra %d días después.", o.Days, o.Close)
	} else {
		out += "\nLas propuestas sin movimiento no se cierran solas."
	}
	return out
}

func (s *session) getReviewSettings(ctx context.Context, in reviewSettingsInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var d reviewSettingsOut
	if err := s.get(ctx, base+"/proposals/settings", &d); err != nil {
		return "", err
	}
	return d.say(), nil
}

func (s *session) setReviewSettings(ctx context.Context, in setReviewSettingsInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	body := map[string]any{}
	if in.Required != nil {
		body["review_required"] = *in.Required
	}
	if in.Min != nil {
		body["review_min"] = *in.Min
	}
	if in.DismissOnPush != nil {
		body["review_dismiss_on_push"] = *in.DismissOnPush
	}
	if in.AskOwners != nil {
		body["review_ask_owners"] = *in.AskOwners
	}
	if in.LabelRules != nil {
		body["label_rules"] = *in.LabelRules
	}
	if in.ReminderDays != nil {
		body["review_reminder_days"] = *in.ReminderDays
	}
	if in.Resolved != nil {
		body["require_resolved"] = *in.Resolved
	}
	if in.StaleEnabled != nil {
		body["stale_enabled"] = *in.StaleEnabled
	}
	if in.StaleDays != nil {
		body["stale_days"] = *in.StaleDays
	}
	if in.StaleClose != nil {
		body["stale_close_days"] = *in.StaleClose
	}
	if len(body) == 0 {
		return "", errors.New("manda al menos uno de «required», «min», «dismiss_on_push», «ask_owners», «label_rules», «reminder_days», «require_resolved» o «stale_…»")
	}
	var d reviewSettingsOut
	if err := s.call(ctx, http.MethodPut, base+"/proposals/settings", body, &d); err != nil {
		return "", err
	}
	return d.say(), nil
}
