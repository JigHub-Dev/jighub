package mcpsrv

// Probar una zona protegida: GET …/rules/simulate.

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type simulateZoneInput struct {
	textInput
	Project string   `json:"project" jsonschema:"org/proyecto"`
	Paths   []string `json:"paths" jsonschema:"patrones de jig.toml, como migrations/** o **/*.sql"`
	Last    int      `json:"last,omitempty" jsonschema:"cuántos cambios de principal mirar: 100 si no se dice, hasta 500"`
}

func registerZoneSimulation(srv *mcp.Server, s *session) {
	add(srv, "simulate_zone", "Probar una zona protegida", "De los últimos cambios del tronco principal, cuáles habría retenido una zona protegida con estos patrones. Úsalo antes de proponer una zona en jig.toml. No cambia nada.", true, s.simulateZone)
}

func (s *session) simulateZone(ctx context.Context, in simulateZoneInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if len(in.Paths) == 0 {
		return "", errors.New("faltan los patrones (paths)")
	}
	q := url.Values{"path": in.Paths}
	if in.Last > 0 {
		q.Set("last", strconv.Itoa(in.Last))
	}
	var d struct {
		Looked  int `json:"looked"`
		Matched int `json:"matched"`
		Changes []struct {
			Tx    uint64   `json:"tx"`
			Agent string   `json:"agent"`
			Files []string `json:"files"`
			Total int      `json:"total"`
		} `json:"changes"`
	}
	if err := s.get(ctx, base+"/rules/simulate?"+q.Encode(), &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	t.line("Habría retenido %d de los últimos %d cambios.", d.Matched, d.Looked)
	if len(d.Changes) > 0 {
		t.open()
		for _, x := range d.Changes {
			more := ""
			if x.Total > len(x.Files) {
				more = " y " + strconv.Itoa(x.Total-len(x.Files)) + " más"
			}
			t.line("- @%d · %s · %d archivos en la zona: %s%s", x.Tx, t.inline(x.Agent, 80), x.Total, t.inline(strings.Join(x.Files, ", "), 500), more)
		}
		t.close()
	}
	if d.Matched > len(d.Changes) {
		t.line("Hay más: se listan los %d más nuevos de %d. Con last miras menos cambios hacia atrás.", len(d.Changes), d.Matched)
	}
	return t.finish(), nil
}
