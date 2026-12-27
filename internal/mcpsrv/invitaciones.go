package mcpsrv

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/enclaro"
)

type inviteLinkInput struct {
	Target string `json:"target" jsonschema:"organización u org/proyecto"`
	Action string `json:"action" jsonschema:"create, list, revoke (enlaces); pending, cancel (invitaciones por nombre a una organización)"`
	Role   string `json:"role,omitempty" jsonschema:"para create: reader, contributor o maintainer"`
	Uses   int    `json:"uses,omitempty" jsonschema:"para create: de 1 a 100"`
	Hours  int    `json:"hours,omitempty" jsonschema:"para create: de 1 a 720"`
	Note   string `json:"note,omitempty"`
	Until  string `json:"access_until,omitempty" jsonschema:"para create en un proyecto: último día del acceso, AAAA-MM-DD"`
	ID     string `json:"id,omitempty" jsonschema:"para revoke y cancel"`
	idemInput
}

func registerInviteLinks(srv *mcp.Server, s *session) {
	addCreate(srv, "manage_invite_links", "Invitaciones: enlaces y pendientes", "Enlaces de invitación a una organización o proyecto e invitaciones pendientes. Pide org.invites o project.invites. Crear un enlace lo hace una persona: un agente los ve y los anula.", s.inviteLinks)
}

func (s *session) inviteLinks(ctx context.Context, in inviteLinkInput) (string, error) {
	var path string
	var err error
	if strings.Contains(in.Target, "/") {
		if path, err = projectPath(in.Target); err != nil {
			return "", err
		}
	} else if !isOrgName(in.Target) || strings.Contains(in.Target, ".") {
		return "", errors.New("«target» es una organización u organización/proyecto")
	} else {
		path, _ = orgPath(in.Target)
	}
	t := &text{}
	switch in.Action {
	case "pending", "cancel":
		if strings.Contains(in.Target, "/") {
			return "", errors.New("«pending» y «cancel» son de una organización")
		}
		return s.pendingInvites(ctx, path+"/invitations", in)
	}
	path += "/invite-links"
	switch in.Action {
	case "create":
		var out struct {
			ID   string `json:"id"`
			URL  string `json:"url"`
			Uses int    `json:"uses"`
		}
		body := map[string]any{"role": in.Role, "uses": in.Uses, "hours": in.Hours, "note": in.Note}
		if in.Until != "" {
			body["access_until"] = in.Until
		}
		if err := s.call(ctx, http.MethodPost, path, body, &out); err != nil {
			return "", err
		}
		t.line("%s (%d usos; id %s). La dirección solo se enseña ahora.", out.URL, out.Uses, out.ID)
	case "list":
		var out []struct {
			ID      string    `json:"id"`
			Role    string    `json:"role"`
			State   string    `json:"state"`
			Uses    int       `json:"uses"`
			Used    int       `json:"used"`
			Joined  []string  `json:"joined"`
			Expires time.Time `json:"expires_at"`
			Until   string    `json:"access_expires_at"`
		}
		if err := s.call(ctx, http.MethodGet, path, nil, &out); err != nil {
			return "", err
		}
		if len(out) == 0 {
			t.line("No hay enlaces.")
		}
		for _, l := range out {
			state := enClaro(l.State)
			switch l.State {
			case "active":
				state += " (vence " + l.Expires.UTC().Format("2006-01-02") + ")"
			case "expired":
				state += " (el " + l.Expires.UTC().Format("2006-01-02") + ")"
			}
			t.line("%s %s %s %d/%d %s", l.ID, enclaro.Rol(l.Role), state, l.Used, l.Uses, strings.Join(l.Joined, ", "))
			if l.Until != "" {
				t.line("  su acceso caduca: %s", l.Until)
			}
		}
	case "revoke":
		id, err := uuid.Parse(in.ID)
		if err != nil {
			return "", errors.New("«id» es el que da list")
		}
		if err := s.call(ctx, http.MethodDelete, path+"/"+id.String(), nil, nil); err != nil {
			return "", err
		}
		t.line("Enlace anulado.")
	default:
		return "", errors.New("«action» es create, list, revoke, pending o cancel")
	}
	return t.finish(), nil
}
