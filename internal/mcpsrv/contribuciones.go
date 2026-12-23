package mcpsrv

// Cuánto hizo cada miembro y cada agente de una organización. Lo decide /api/v1.

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type orgContributionsInput struct {
	Org     string `json:"org" jsonschema:"organización"`
	Days    int    `json:"days,omitempty" jsonschema:"últimos días, 1 a 366 (7)"`
	Since   string `json:"since,omitempty" jsonschema:"desde AAAA-MM-DD"`
	Until   string `json:"until,omitempty" jsonschema:"hasta AAAA-MM-DD"`
	Project string `json:"project,omitempty" jsonschema:"solo ese proyecto (nombre corto)"`
}

func registerOrgContributions(srv *mcp.Server, s *session) {
	add(srv, "org_contributions", "Contribuciones de la organización", "Qué hizo cada miembro y agente en sus proyectos, en CSV. Solo dueños, con org.audit.read.", true, s.orgContributions)
}

func (s *session) orgContributions(ctx context.Context, in orgContributionsInput) (string, error) {
	if in.Org == "" || in.Org == "." || in.Org == ".." || strings.ContainsAny(in.Org, "/?#%") {
		return "", errors.New("«org» es el nombre corto de la organización")
	}
	q := url.Values{"format": {"csv"}}
	if in.Days != 0 {
		q.Set("days", strconv.Itoa(in.Days))
	}
	for name, v := range map[string]string{"since": in.Since, "until": in.Until, "project": in.Project} {
		if v != "" {
			q.Set(name, v)
		}
	}
	return s.cuttableFile(ctx, "/api/v1/orgs/"+url.PathEscape(in.Org)+"/contributions?"+q.Encode(), accessCSVMax, "el informe", "pide menos días o un proyecto")
}
