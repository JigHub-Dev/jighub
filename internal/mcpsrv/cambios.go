package mcpsrv

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// list_changes: los cambios de un proyecto, o los que tocaron un archivo o carpeta, filtrados por agente, persona y fechas. Es GET
// …/changes, con sus permisos y topes; aquí solo se pasa a texto corto. Agente, persona y motivo son texto ajeno.

type listChangesInput struct {
	Project string `json:"project" jsonschema:"organización/proyecto"`
	Path    string `json:"path,omitempty" jsonschema:"solo los que tocaron este archivo o carpeta (ruta exacta; una carpeta que ya no existe, acabada en /)"`
	Agent   string `json:"agent,omitempty" jsonschema:"solo los de este agente"`
	Person  string `json:"person,omitempty" jsonschema:"solo los de esta persona, tal como aparece en el cambio"`
	Since   string `json:"since,omitempty" jsonschema:"desde: AAAA-MM-DD (UTC) o hace 2h, 3d…"`
	Until   string `json:"until,omitempty" jsonschema:"hasta: con los mismos formatos; una fecha entra entera"`
	Review  string `json:"review,omitempty" jsonschema:"solo los de ese estado de revisión: sin-revisar, con-reparos, revisado o reparos-resueltos"`
	After   string `json:"after,omitempty" jsonschema:"para seguir: el valor que dio la respuesta anterior"`
	textInput
}

func (s *session) listChanges(ctx context.Context, in listChangesInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	q := url.Values{"limit": {"30"}}
	for k, v := range map[string]string{"path": in.Path, "agent": in.Agent, "human": in.Person, "since": in.Since, "until": in.Until, "review": in.Review, "cursor": in.After} {
		if strings.TrimSpace(v) != "" {
			q.Set(k, strings.TrimSpace(v))
		}
	}
	var d page[struct {
		Tx        uint64     `json:"tx"`
		Kind      string     `json:"kind"`
		Agent     string     `json:"agent"`
		Human     string     `json:"human"`
		Motive    string     `json:"motive"`
		CreatedAt *time.Time `json:"created_at"`
	}]
	if err := s.get(ctx, base+"/changes?"+q.Encode(), &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	switch {
	case len(d.Data) == 0 && d.Next == "":
		t.line("Ningún cambio con eso.")
	case len(d.Data) == 0:
		t.line("Nada en el tramo mirado; queda historia.")
	default:
		t.line("%d cambio(s), del más nuevo al más viejo.", len(d.Data))
		t.open()
		for _, c := range d.Data {
			who := t.path(c.Agent)
			if c.Human != "" && c.Human != c.Agent {
				who += " (de " + t.path(c.Human) + ")"
			}
			date := ""
			if c.CreatedAt != nil {
				date = " " + c.CreatedAt.UTC().Format(time.DateOnly)
			}
			kind := ""
			if c.Kind == "revert" {
				kind = " [reversión]"
			}
			t.line("@%s%s%s %s: %s", strconv.FormatUint(c.Tx, 10), date, kind, who, clip(t.path(c.Motive), changeLine))
		}
		t.close()
	}
	if d.Next != "" {
		t.line("Quedan más: repite con after=%q.", d.Next)
	}
	return t.finish(), nil
}
