package mcpsrv

import (
	"context"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/enclaro"
)

type membersInput struct {
	Project       string `json:"project,omitempty" jsonschema:"en vez de org: quién tiene acceso dado en ese proyecto, org/proyecto; pide project.settings"`
	UnlinkedNames bool   `json:"unlinked_names,omitempty" jsonschema:"con org: los nombres que firmaron cambios en jig y no son de ninguna cuenta; pide administrar la organización"`
	Org           string `json:"org,omitempty" jsonschema:"la organización"`
	Search        string `json:"search,omitempty" jsonschema:"texto en el nombre de usuario o en el nombre"`
	Role          string `json:"role,omitempty" jsonschema:"reader, contributor, maintainer u owner"`
	Kind          string `json:"kind,omitempty" jsonschema:"person o agent"`
	Cursor        string `json:"cursor,omitempty" jsonschema:"cursor de la respuesta anterior"`
	CSV           bool   `json:"csv,omitempty" jsonschema:"true: la lista entera en CSV, con los equipos de cada quien"`
}

func registerMembers(srv *mcp.Server, s *session) {
	add(srv, "list_assignees", "A quién se puede asignar", "Quién puede ser responsable de un issue o de una propuesta de un proyecto (miembros, externos y agentes), por cómo empieza su nombre. Pide project.land.", true, s.listAssignees) // responsables_posibles.go
	add(srv, "list_members", "Miembros de la organización", "Quién es de una organización, con su rol, buscando por nombre o filtrando por rol y por personas o agentes; con csv, la lista entera con sus equipos. Con project, los accesos directos de un proyecto. Pide org.read.", true, s.listMembers)
}

func (s *session) listMembers(ctx context.Context, in membersInput) (string, error) {
	// organizacion_accesos_y_envios.go
	if in.Project != "" {
		return s.directAccess(ctx, in)
	}
	if in.UnlinkedNames {
		return s.unlinkedNames(ctx, in)
	}
	path, err := teamsPath(in.Org)
	if err != nil {
		return "", err
	}
	path = strings.TrimSuffix(path, "/teams") + "/members"
	q := url.Values{}
	for k, v := range map[string]string{"q": in.Search, "role": in.Role, "kind": in.Kind, "cursor": in.Cursor} {
		if v != "" {
			q.Set(k, v)
		}
	}
	if in.CSV {
		q.Del("cursor")
		path += "-export"
	}
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	if in.CSV {
		data, _, size, err := s.download(ctx, path, accessCSVMax)
		if err != nil {
			return "", err
		}
		if size > accessCSVMax {
			return "", errTooLong("la lista", accessCSVMax, "acótala con search, role o kind")
		}
		t := newText(ctx, textInput{})
		t.foreign(func() { t.code(string(data), len(data)) })
		return t.finish(), nil
	}
	var pg struct {
		Data []struct {
			Handle string `json:"handle"`
			Name   string `json:"display_name"`
			Kind   string `json:"kind"`
			Role   string `json:"role"`
		} `json:"data"`
		Next string `json:"next_cursor"`
	}
	if err := s.get(ctx, path, &pg); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	if len(pg.Data) == 0 {
		t.line("Nadie cumple eso.")
	} else {
		t.foreign(func() {
			for _, m := range pg.Data {
				t.line("@%s %s %s %s", m.Handle, m.Kind, enclaro.Rol(m.Role), t.inline(m.Name, 80))
			}
		})
	}
	if pg.Next != "" {
		t.line("Hay más: cursor %s", pg.Next)
	}
	return t.finish(), nil
}
