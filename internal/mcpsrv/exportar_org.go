package mcpsrv

// Los datos de una organización desde MCP. Lo decide /api/v1: pide authz.OrgExport marcado en el token.

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type orgExportInput struct {
	Organization string `json:"organization" jsonschema:"organización (nombre corto)"`
	Sections     string `json:"sections,omitempty" jsonschema:"separadas por comas (miembros, equipos, tableros…); sin ellas, cuáles hay"`
}

func registerOrgExport(srv *mcp.Server, s *session) {
	add(srv, "export_organization", "Datos de una organización", "Exporta miembros, accesos, reglas y proyectos de una organización, sin correos ni secretos. Solo si te lo pidieron. Pide org.export y ser dueño.", true, s.exportOrganization)
}

func (s *session) exportOrganization(ctx context.Context, in orgExportInput) (string, error) {
	org := strings.TrimSpace(in.Organization)
	if org == "" || org == "." || org == ".." || strings.ContainsAny(org, "/?#%") {
		return "", errors.New("«organization» es el nombre corto de la organización, por ejemplo acme")
	}
	path := "/api/v1/orgs/" + url.PathEscape(org) + "/export"
	if in.Sections != "" {
		path += "?section=" + url.QueryEscape(in.Sections)
	}
	var data map[string]json.RawMessage
	if err := s.get(ctx, path, &data); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	keys := make([]string, 0, len(data))
	for k := range data {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	if in.Sections == "" {
		for _, k := range keys {
			var rows []json.RawMessage
			if json.Unmarshal(data[k], &rows) == nil && k != "recortado" {
				t.line("%s: %d", k, len(rows))
			}
		}
		t.line("Pide las que necesites con «sections». El archivo entero se baja con: jh org exportar %s", org)
		return t.finish(), nil
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return "", err
	}
	t.open() // nombres, descripciones y tarjetas los escribieron otras personas
	t.code(string(raw), 40000)
	t.close()
	return t.finish(), nil
}
