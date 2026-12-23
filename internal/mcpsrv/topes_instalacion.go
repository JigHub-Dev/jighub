package mcpsrv

// Topes de toda la instalación: /api/v1/instance/caps. Solo para la persona que la administra; por aquí solo se endurecen.

import (
	"context"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerInstanceCaps(srv *mcp.Server, s *session) {
	add(srv, "instance_caps", "Ver los topes de la instalación", "Visibilidad máxima, modo privado y días que puede durar un token en toda la instalación. Solo para la persona que la administra.", true, s.instanceCaps)
	add(srv, "set_instance_caps", "Endurecer los topes de la instalación", "Topes para TODA la instalación; confirm cierra además lo que hoy se ve de más, y eso no se deshace solo. Por aquí no se aflojan. Hazlo solo si te lo pidieron. Solo el administrador de la instalación, con token sin recortar e instance.manage.", false, s.setInstanceCaps)
}

type instanceCapsIn struct{}

type setInstanceCapsIn struct {
	MaxVisibility string `json:"max_visibility,omitempty" jsonschema:"internal o private: nada más visible que eso"`
	PrivateMode   bool   `json:"private_mode,omitempty" jsonschema:"true: sin sesión ni token no se ve nada"`
	MaxTokenDays  int    `json:"max_token_days,omitempty" jsonschema:"días que puede durar un token como mucho (1 a 90)"`
	Confirm       bool   `json:"confirm,omitempty" jsonschema:"acepta que se cierre lo que hoy se ve más que el tope"`
}

type capsState struct {
	MaxVisibility string `json:"max_visibility"`
	PrivateMode   bool   `json:"private_mode"`
	MaxTokenDays  int    `json:"max_token_days"`
	Closed        struct {
		Projects int `json:"projects"`
		Boards   int `json:"boards"`
		Snippets int `json:"snippets"`
	} `json:"closed"`
}

func (s *session) instanceCaps(ctx context.Context, _ instanceCapsIn) (string, error) {
	var out capsState
	if err := s.get(ctx, "/api/v1/instance/caps", &out); err != nil {
		return "", err
	}
	return capsText(ctx, out), nil
}

func (s *session) setInstanceCaps(ctx context.Context, in setInstanceCapsIn) (string, error) {
	body := map[string]any{"confirm": in.Confirm}
	if in.MaxVisibility != "" {
		body["max_visibility"] = in.MaxVisibility
	}
	if in.PrivateMode {
		body["private_mode"] = true
	}
	if in.MaxTokenDays != 0 {
		body["max_token_days"] = in.MaxTokenDays
	}
	var out capsState
	if err := s.call(ctx, http.MethodPut, "/api/v1/instance/caps", body, &out); err != nil {
		return "", err
	}
	return capsText(ctx, out), nil
}

func capsText(ctx context.Context, l capsState) string {
	t := newText(ctx, textInput{})
	t.line("Visibilidad máxima: %s", l.MaxVisibility)
	t.line("Modo privado: %v", l.PrivateMode)
	t.line("Días de token como mucho (0 sin tope): %d", l.MaxTokenDays)
	if c := l.Closed; c.Projects+c.Boards+c.Snippets > 0 {
		t.line("Cerrado: %d proyectos, %d tableros, %d fragmentos.", c.Projects, c.Boards, c.Snippets)
	}
	return t.finish()
}
