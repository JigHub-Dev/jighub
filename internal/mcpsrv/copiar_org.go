package mcpsrv

// Comparar la configuración de dos organizaciones de la misma dueña. Lo decide /api/v1; copiar se hace en la web.

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type orgConfigCompareInput struct {
	Org  string `json:"org" jsonschema:"organización que se quiere dejar como la otra"`
	From string `json:"from" jsonschema:"organización que se toma como origen"`
}

func registerOrgConfigCompare(srv *mcp.Server, s *session) {
	add(srv, "compare_org_settings", "Comparar la configuración de dos organizaciones",
		"Diferencias en privilegios de miembros, seguridad, roles propios y equipos. Dueño de las dos, con org.security.read. No cambia nada: copiar lo hace una persona en la web.",
		true, s.compareOrgSettings)
}

func (s *session) compareOrgSettings(ctx context.Context, in orgConfigCompareInput) (string, error) {
	for _, x := range []string{in.Org, in.From} {
		if x == "" || x == "." || x == ".." || strings.ContainsAny(x, "/?#%") {
			return "", errors.New("«org» y «from» son nombres cortos de organización")
		}
	}
	data, _, size, err := s.download(ctx, "/api/v1/orgs/"+url.PathEscape(in.Org)+"/config-compare?from="+url.QueryEscape(in.From), accessCSVMax)
	if err != nil {
		return "", err
	}
	if size > accessCSVMax {
		return "", errTooLong("la comparación", accessCSVMax, "mírala en la web")
	}
	return string(data), nil
}
