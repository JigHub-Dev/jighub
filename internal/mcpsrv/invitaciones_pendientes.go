package mcpsrv

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"

	"jighub/internal/enclaro"
)

// pendingInvites son las invitaciones por nombre sin contestar (acciones pending y cancel de manage_invite_links).
func (s *session) pendingInvites(ctx context.Context, path string, in inviteLinkInput) (string, error) {
	t := &text{}
	if in.Action == "cancel" {
		id, err := uuid.Parse(in.ID)
		if err != nil {
			return "", errors.New("«id» es el que da pending")
		}
		if err := s.call(ctx, http.MethodDelete, path+"/"+id.String(), nil, nil); err != nil {
			return "", err
		}
		t.line("Invitación anulada.")
		return t.finish(), nil
	}
	var out []struct {
		ID      string    `json:"id"`
		Handle  string    `json:"handle"`
		Role    string    `json:"role"`
		Expires time.Time `json:"expires_at"`
	}
	if err := s.call(ctx, http.MethodGet, path, nil, &out); err != nil {
		return "", err
	}
	if len(out) == 0 {
		t.line("No hay invitaciones sin contestar.")
	}
	for _, i := range out {
		t.line("%s @%s %s vence %s", i.ID, i.Handle, enclaro.Rol(i.Role), i.Expires.UTC().Format("2006-01-02"))
	}
	return t.finish(), nil
}
