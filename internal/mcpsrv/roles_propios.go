package mcpsrv

// Los roles propios de la organización. Solo lectura; lo decide /api/v1.

import (
	"context"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerCustomRoles(srv *mcp.Server, s *session) {
	add(srv, "list_custom_roles", "Roles propios de la organización", "Los roles propios de una organización: nombre, rol de base y permisos que suman. Definirlos y ponerlos es de una persona en la web. Pide org.read.", true, s.listCustomRoles)
}

func (s *session) listCustomRoles(ctx context.Context, in teamsInput) (string, error) {
	path, err := teamsPath(in.Org)
	if err != nil {
		return "", err
	}
	path = strings.TrimSuffix(path, "/teams") + "/roles"
	if in.Cursor != "" {
		path += "?cursor=" + url.QueryEscape(in.Cursor)
	}
	var pg struct {
		Data []struct {
			Name        string   `json:"name"`
			Base        string   `json:"base"`
			Permissions []string `json:"permissions"`
		} `json:"data"`
		NextCursor string `json:"next_cursor"`
	}
	if err := s.get(ctx, path, &pg); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	if len(pg.Data) == 0 {
		t.line("La organización no tiene roles propios.")
		return t.finish(), nil
	}
	// Los nombres los escribió un dueño de la organización.
	t.open()
	for _, x := range pg.Data {
		t.line("%s: %s y además %s", t.inline(x.Name, 80), t.inline(x.Base, 20), t.inline(strings.Join(x.Permissions, ", "), 200))
	}
	t.close()
	if pg.NextCursor != "" {
		t.line("Hay más: cursor=%s", pg.NextCursor)
	}
	return t.finish(), nil
}
