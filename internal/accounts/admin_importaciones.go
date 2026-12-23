package accounts

import (
	"context"

	"jighub/internal/audit"
)

// AdminForgetLeftover quita el apunte de una importación que no terminó: aquí se decide el permiso y se deja el evento;
// `forget` lo quita y dice qué proyecto de jig era.
func (s *Service) AdminForgetLeftover(ctx context.Context, c Caller, id string, forget func() (string, error)) (string, error) {
	if err := s.mustAdminWithToken(ctx, c, "importaciones"); err != nil {
		return "", err
	}
	name, err := forget()
	if err != nil {
		return "", err
	}
	ev := audit.Event{Action: audit.ImportLeftoverForgotten, ResourceKind: "import", ResourceID: id, IP: c.IP,
		Detail: map[string]any{"proyecto_en_jig": name}}.By(c.Actor)
	return name, audit.Record(ctx, s.q, ev)
}
