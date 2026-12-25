package mcpsrv

import (
	"context"
	"net/url"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type projectStatsInput struct {
	Project   string `json:"project" jsonschema:"org/proyecto"`
	Days      int    `json:"days,omitempty" jsonschema:"7, 30 (por defecto) o 90"`
	Trunk     string `json:"trunk,omitempty" jsonschema:"otro tronco; sin él, principal"`
	restInput        // corte.go
}

const statsCSVMax = 256 << 10

type reliabilityInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Days    int    `json:"days,omitempty" jsonschema:"7, 30 (por defecto) o 90"`
}

func (s *session) projectReliability(ctx context.Context, in reliabilityInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	path := base + "/stats/reliability"
	if in.Days != 0 {
		path += "?days=" + strconv.Itoa(in.Days)
	}
	type group struct {
		Name      string `json:"name"`
		Entered   int    `json:"entered"`
		Reverted  int    `json:"reverted"`
		Reapplied int    `json:"reapplied"`
	}
	var out struct {
		Days    int      `json:"days"`
		Enabled bool     `json:"verification_enabled"`
		Percent *float64 `json:"green_percent"`
		Broken  *int64   `json:"broken_seconds"`
		Red     bool     `json:"red"`
		Reverts *struct {
			Entered   int     `json:"entered"`
			Reverted  int     `json:"reverted"`
			Reapplied int     `json:"reapplied"`
			Agents    []group `json:"agents"`
			Models    []group `json:"models"`
		} `json:"reverts"`
	}
	if err := s.get(ctx, path, &out); err != nil {
		return "", err
	}
	t := &text{}
	switch {
	case !out.Enabled:
		t.line("La verificación está apagada: no hay verde que medir.")
	case out.Percent == nil || out.Broken == nil:
		t.line("Todavía no hay verde que medir.")
	default:
		t.line("En verde el %.1f %% de los últimos %d días; roto %d s.", *out.Percent, out.Days, *out.Broken)
	}
	if out.Red {
		t.line("Ahora está en rojo.")
	}
	rv := out.Reverts
	if rv == nil {
		t.line("jig no respondió la reversión.")
		return t.finish(), nil
	}
	t.line("Entraron %d, revertidos %d, reaplicados %d.", rv.Entered, rv.Reverted, rv.Reapplied)
	table := func(title string, rows []group) {
		for _, g := range rows {
			t.line("- %s %s: entraron %d, revertidos %d, reaplicados %d", title, t.inline(g.Name, 80), g.Entered, g.Reverted, g.Reapplied)
		}
	}
	table("agente", rv.Agents)
	table("modelo", rv.Models)
	return t.finish(), nil
}

func registerStats(srv *mcp.Server, s *session) {
	add(srv, "project_reliability", "Verde y reversiones", "Qué parte del tiempo estuvo el tronco en verde y cuántos cambios se revirtieron y reaplicaron, en total, por agente y por modelo.", true, s.projectReliability)
	add(srv, "review_metrics", "Revisión y reglas saltadas", "Cuánto se mira lo que entra, cuánto tardan la primera revisión, la aprobación y la unión, qué propuestas llevan más esperando y a quién, y qué reglas se saltaron. Solo miembros.", true, s.reviewMetrics)
	add(srv, "project_stats_csv", "Estadísticas de los cambios en CSV", "Total, lands por día y por agente, carpeta y (si eres miembro del proyecto) persona, en CSV.", true, s.projectStatsCSV)
}

func (s *session) projectStatsCSV(ctx context.Context, in projectStatsInput) (string, error) {
	path, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	path += "/stats?format=csv"
	if in.Days != 0 {
		path += "&days=" + strconv.Itoa(in.Days)
	}
	if in.Trunk != "" {
		path += "&trunk=" + url.QueryEscape(in.Trunk)
	}
	csv, err := s.cuttableFile(ctx, path, statsCSVMax, "el archivo", "pide menos días")
	if err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	t.foreign(func() { t.code(csv, len(csv)) })
	return t.finish(), nil
}
