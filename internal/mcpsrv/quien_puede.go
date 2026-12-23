package mcpsrv

// «Quién puede qué»: el informe de accesos, como tabla CSV. Lo decide /api/v1.

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const accessCSVMax = 200 << 10

// errTooLong es el «no» de lo que no cabe en la respuesta de una herramienta: cuánto se lee aquí y qué hacer.
func errTooLong(what string, limit int, how string) error {
	return fmt.Errorf("%s pasa de %d KiB, que es lo que se lee aquí: %s", what, limit>>10, how)
}

type accessReportInput struct {
	Org       string `json:"org,omitempty" jsonschema:"organización: el informe entero (solo sus dueños)"`
	Project   string `json:"project,omitempty" jsonschema:"org/proyecto: quién puede qué en él (quien lo administra)"`
	Account   string `json:"account,omitempty" jsonschema:"con org, todo lo de esa cuenta"`
	Agent     string `json:"agent,omitempty" jsonschema:"sin org ni project: un agente del que respondes en lugar de ti"`
	restInput        // corte.go
}

func registerAccessReport(srv *mcp.Server, s *session) {
	add(srv, "access_report", "Quién puede qué", "Quién puede qué y de dónde le viene, en CSV; sin org ni project, lo tuyo. Con ellos pide org.access.read o project.access.read.", true, s.accessReport)
}

func (s *session) accessReport(ctx context.Context, in accessReportInput) (string, error) {
	q := url.Values{"format": {"csv"}}
	var path string
	switch {
	case in.Org != "" && in.Project != "":
		return "", errors.New("di org o project, no los dos")
	case in.Project != "":
		base, err := projectPath(in.Project)
		if err != nil {
			return "", err
		}
		path = base + "/access-report"
	case in.Org != "":
		if in.Org == "." || in.Org == ".." || strings.ContainsAny(in.Org, "/?#%") {
			return "", errors.New("«org» es el nombre corto de la organización")
		}
		path = "/api/v1/orgs/" + url.PathEscape(in.Org) + "/access-report"
		if in.Account != "" {
			q.Set("account", in.Account)
		}
	default:
		path = "/api/v1/user/access-report"
		if in.Agent != "" {
			q.Set("agent", strings.TrimPrefix(in.Agent, "@"))
		}
	}
	return s.cuttableFile(ctx, path+"?"+q.Encode(), accessCSVMax, "el informe", "acótalo con project o account")
}
