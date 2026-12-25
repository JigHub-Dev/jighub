package mcpsrv

// Reglas automáticas de issues y tableros: lo que dice la API (/api/v1/projects/{org}/{project}/automations), que es quien
// valida y da permiso. Una regla creada desde aquí queda limitada al token: no puede más que lo que haría el agente a mano.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerRules(srv *mcp.Server, s *session) {
	add(srv, "list_automations", "Ver las reglas automáticas", "Las reglas automáticas de un proyecto: qué hacen, si están encendidas y por qué se apagaron. Pide project.settings.", true, s.listAutomations)
	add(srv, "automation_log", "Registro de las reglas", "Qué regla hizo qué y en qué issue, de lo más nuevo a lo más viejo. Pide project.settings.", true, s.automationLog)
	addCreate(srv, "create_automation", "Crear una regla automática", "Regla que, al pasar algo en los issues, asigna, mueve, etiqueta, archiva, avisa, pone plazo, suelta lo parado o encola (esto, solo personas), con los permisos de este token como tope. Pide project.settings y lo que pediría hacerlo a mano.", s.createAutomation)
	add(srv, "preview_automation", "Probar una regla", "A qué issues afectaría hoy una regla, sin crearla: úsala antes de create_automation, con los mismos campos. Las de opened, fixed y closed enseñan lo de los últimos 30 días; al crearlas solo cuenta lo que pase después. Pide project.settings.", true, s.previewAutomation)
	add(srv, "set_automation", "Pausar o encender una regla", "Pausa o enciende una regla; encenderla la deja a tu nombre y con el alcance de este token. Una regla no se edita: borra y crea otra.", false, s.setAutomation)
	add(srv, "delete_automation", "Borrar una regla", "Borra una regla; lo que hizo se queda en el registro.", false, s.deleteAutomation)
}

type automationsIn struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	textInput
}

type automationLogIn struct {
	automationsIn
	cursorInput
}

// automationRuleIn es lo que dice una regla, para probarla o crearla.
type automationRuleIn struct {
	Project  string `json:"project" jsonschema:"org/proyecto"`
	Trigger  string `json:"trigger" jsonschema:"opened, labeled, fixed, closed o stale"`
	Action   string `json:"action" jsonschema:"con opened, labeled o fixed: assign, move o label; con labeled, además queue (cola de agentes; solo una persona la crea); con opened o labeled, además due (fecha límite a days días); con closed, assign, move, label o archive; con stale, notify o unassign (quita a los agentes asignados)"`
	Label    string `json:"label,omitempty" jsonschema:"labeled: la etiqueta que dispara"`
	AddLabel string `json:"add_label,omitempty" jsonschema:"label: la etiqueta que pone"`
	Assignee string `json:"assignee,omitempty" jsonschema:"assign: persona o agente"`
	Board    int    `json:"board,omitempty" jsonschema:"move y archive: número del tablero"`
	Field    string `json:"field,omitempty" jsonschema:"move: campo de selección"`
	Option   string `json:"option,omitempty" jsonschema:"move: opción del campo"`
	Days     int    `json:"days,omitempty" jsonschema:"stale: días sin actividad; due: días de plazo"`
	Priority string `json:"priority,omitempty" jsonschema:"queue: alta, normal o baja"`
}

type automationCreateIn struct {
	automationRuleIn
	idemInput
}

// fields son los campos dichos de la regla, con el nombre que tienen en la API.
func (in automationRuleIn) fields() map[string]any {
	out := map[string]any{"trigger": in.Trigger, "action": in.Action}
	for k, v := range map[string]string{"label": in.Label, "add_label": in.AddLabel, "assignee": in.Assignee, "field": in.Field, "option": in.Option, "priority": in.Priority} {
		if v != "" {
			out[k] = v
		}
	}
	if in.Board != 0 {
		out["board"] = in.Board
	}
	if in.Days != 0 {
		out["days"] = in.Days
	}
	return out
}

func (s *session) previewAutomation(ctx context.Context, in automationRuleIn) (string, error) {
	path, err := automationsPath(in.Project)
	if err != nil {
		return "", err
	}
	q := url.Values{}
	for k, v := range in.fields() {
		switch x := v.(type) {
		case string:
			q.Set(k, x)
		case int:
			q.Set(k, strconv.Itoa(x))
		}
	}
	var out struct {
		Total  int  `json:"total"`
		Capped bool `json:"capped"`
		Issues []struct {
			Number int    `json:"number"`
			Title  string `json:"title"`
		} `json:"issues"`
	}
	if err := s.get(ctx, path+"/preview?"+q.Encode(), &out); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	more := ""
	if out.Capped {
		more = "más de "
	}
	t.line("Hoy afectaría a %s%d issues. No se ha creado ni cambiado nada.", more, out.Total)
	if len(out.Issues) > 0 {
		t.open()
		for _, x := range out.Issues {
			t.line("#%d %s", x.Number, t.inline(x.Title, 200))
		}
		t.close()
	}
	return t.finish(), nil
}

type automationIDIn struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	ID      string `json:"id" jsonschema:"el id de la regla (list_automations)"`
}

type setAutomationIn struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	ID      string `json:"id" jsonschema:"el id de la regla (list_automations)"`
	Enabled bool   `json:"enabled" jsonschema:"false la pausa"`
}

type automationSheet struct {
	ID          string `json:"id"`
	Description string `json:"description"`
	Enabled     bool   `json:"enabled"`
	Reason      string `json:"disabled_reason"`
	Owner       string `json:"owner"`
	URL         string `json:"url"` // solo al crearla
	ReasonText  string `json:"disabled_reason_text"`
	Waiting     string `json:"waiting_reason"`
	ThrottledAt string `json:"throttled_at"`
}

func automationsPath(project string) (string, error) {
	base, err := projectPath(project)
	if err != nil {
		return "", err
	}
	return base + "/automations", nil
}

func automationPath(project, id string) (string, error) {
	base, err := automationsPath(project)
	if err != nil {
		return "", err
	}
	u, err := uuid.Parse(id)
	if err != nil {
		return "", errors.New("«id» es el de la regla: míralo con list_automations")
	}
	return base + "/" + u.String(), nil
}

func (t *text) automation(r automationSheet) {
	state := "encendida"
	if !r.Enabled {
		state = "pausada"
		if r.Reason != "" {
			state = "apagada sola: " + t.inline(r.Reason, 40)
		}
	}
	t.line("- %s [%s] de %s (id %s)", t.inline(r.Description, 300), state, t.inline(r.Owner, 60), r.ID)
	if !r.Enabled && r.ReasonText != "" {
		t.line("  por qué: %s Arréglalo y enciéndela con set_automation.", t.inline(r.ReasonText, 300))
	}
	if r.Waiting != "" {
		t.line("  encendida pero sin actuar: %s", t.inline(r.Waiting, 300))
	}
	if r.ThrottledAt != "" {
		t.line("  frenada por el tope el %s (30 acciones por hora y regla, 100 por proyecto): lo que falta espera", t.inline(r.ThrottledAt, 40))
	}
}

func (s *session) listAutomations(ctx context.Context, in automationsIn) (string, error) {
	path, err := automationsPath(in.Project)
	if err != nil {
		return "", err
	}
	rules, _, err := allPages[automationSheet](ctx, s, path)
	if err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(rules) == 0 {
		t.line("No hay reglas.")
		return t.finish(), nil
	}
	t.open()
	for _, r := range rules {
		t.automation(r)
	}
	t.close()
	return t.finish(), nil
}

func (s *session) automationLog(ctx context.Context, in automationLogIn) (string, error) {
	path, err := automationsPath(in.Project)
	if err != nil {
		return "", err
	}
	var out page[struct {
		Rule   string `json:"rule_id"`
		Issue  int    `json:"issue"`
		Result string `json:"result"`
		Code   string `json:"code"`
		At     string `json:"at"`
		Why    string `json:"code_text"`
	}]
	if err := s.get(ctx, withCursor(path+"/runs?limit=100", in.Cursor), &out); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(out.Data) == 0 {
		t.line("Las reglas no han hecho nada. Se miran cada minuto («stale», cada hora) y, salvo «stale», solo cuenta lo que pasa desde que se crearon o encendieron; list_automations dice si alguna está apagada o esperando.")
	}
	for _, x := range out.Data {
		rule := x.Rule
		if rule == "" {
			rule = "borrada"
		}
		why := x.Code
		if x.Why != "" {
			why = x.Code + ": " + t.inline(x.Why, 300)
		}
		t.line("%s #%d %s %s (regla %s)", x.At, x.Issue, enClaro(x.Result), why, rule)
	}
	out.more(t)
	return t.finish(), nil
}

func (s *session) createAutomation(ctx context.Context, in automationCreateIn) (string, error) {
	path, err := automationsPath(in.Project)
	if err != nil {
		return "", err
	}
	var out automationSheet
	if err := s.post(ctx, path, in.fields(), &out); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	t.line("Creada:")
	t.open()
	t.automation(out)
	t.close()
	if out.URL != "" {
		t.line("%s", t.inline(out.URL, 300))
	}
	t.line("Para deshacerlo: set_automation la pausa y delete_automation con id=%s la borra.", t.inline(out.ID, 40))
	return t.finish(), nil
}

func (s *session) setAutomation(ctx context.Context, in setAutomationIn) (string, error) {
	path, err := automationPath(in.Project, in.ID)
	if err != nil {
		return "", err
	}
	var out automationSheet
	if err := s.call(ctx, http.MethodPatch, path, map[string]any{"enabled": in.Enabled}, &out); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	t.open()
	t.automation(out)
	t.close()
	return t.finish(), nil
}

func (s *session) deleteAutomation(ctx context.Context, in automationIDIn) (string, error) {
	path, err := automationPath(in.Project, in.ID)
	if err != nil {
		return "", err
	}
	if err := s.call(ctx, http.MethodDelete, path, nil, nil); err != nil {
		return "", err
	}
	return "Borrada la regla." + trashedByAgent, nil
}
