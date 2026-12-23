package mcpsrv

// Crear una organización. Lo decide /api/v1: org.create marcado y una persona.

import (
	"context"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type orgCreateInput struct {
	Slug   string `json:"slug" jsonschema:"nombre corto, el de la dirección"`
	Name   string `json:"name,omitempty" jsonschema:"nombre visible; sin él, el corto"`
	Public bool   `json:"public,omitempty" jsonschema:"true si nace pública; sin decirlo, privada"`
	idemInput
}

func registerOrgCreate(srv *mcp.Server, s *session) {
	addCreate(srv, "create_organization", "Crear una organización", "Crea una organización a nombre de la persona, que queda como dueña. Solo si te lo pidieron. Pide org.create.", s.createOrg)
}

func (s *session) createOrg(ctx context.Context, in orgCreateInput) (string, error) {
	var out struct {
		Slug string `json:"slug"`
		URL  string `json:"url"`
	}
	body := map[string]any{"slug": in.Slug, "name": in.Name, "private": !in.Public}
	if err := s.call(ctx, http.MethodPost, "/api/v1/orgs", body, &out); err != nil {
		return "", err
	}
	said := "Organización creada: " + out.Slug + "."
	if out.URL != "" {
		said += "\n" + oneLine(out.URL, 300)
	}
	return said + "\nSu primer proyecto se crea con create_project.", nil
}
