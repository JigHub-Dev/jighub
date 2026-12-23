package mcpsrv

// Lo enviado sobre una versión de propuesta, para `analysis_results` y `upload_analysis`. Lo que trae un informe lo escribió
// quien lo envió: va entre las marcas de texto ajeno.

import (
	"context"
	"slices"
	"strconv"
	"strings"
)

type proposalReports struct {
	URL            string `json:"url"` // solo al enviarlos
	Version        int    `json:"version"`
	EarlierVersion int    `json:"earlier_version"`
	Reports        []struct {
		Kind         string            `json:"kind"`
		Tool         string            `json:"tool"`
		Category     string            `json:"category"`
		Results      int               `json:"results"`
		Omitted      int               `json:"omitted"`
		LinesTotal   int64             `json:"lines_total"`
		LinesCovered int64             `json:"lines_covered"`
		Findings     []analysisFinding `json:"findings"`
		Files        []struct {
			Path         string     `json:"path"`
			LinesTotal   int        `json:"lines_total"`
			LinesCovered int        `json:"lines_covered"`
			Uncovered    [][2]int32 `json:"uncovered"`
		} `json:"files"`
	} `json:"reports"`
}

// proposalReports escribe lo de una versión; con only, solo lo de ese archivo.
func (t *text) proposalReports(x proposalReports, only string) {
	if len(x.Reports) == 0 {
		t.line("La versión %d no tiene informes.", x.Version)
		if x.EarlierVersion > 0 {
			t.line("Los hay de una versión anterior, la %d: en «Archivos» se marcan los resultados de los archivos que siguen igual.", x.EarlierVersion)
		}
		return
	}
	t.line("Informes de la versión %d:", x.Version)
	t.open()
	for _, r := range x.Reports {
		what := strconv.Itoa(r.Results) + " resultados"
		if r.Kind == "coverage" {
			what = strconv.FormatInt(r.LinesCovered, 10) + " de " + strconv.FormatInt(r.LinesTotal, 10) + " líneas cubiertas"
		}
		if r.Omitted > 0 {
			what += ", " + strconv.Itoa(r.Omitted) + " fuera de la versión"
		}
		t.line("- %s %s %s: %s", t.inline(r.Kind, 20), t.inline(r.Tool, 80), t.inline(r.Category, 80), what)
		for _, f := range r.Findings {
			if only != "" && f.Path != only {
				continue
			}
			fresh := ""
			if f.New {
				fresh = " (nuevo: no está en el tronco)"
			}
			t.line("    %s:%d %s %s %s%s: %s", t.path(f.Path), f.Line, t.inline(f.Level, 10), t.inline(f.Severity, 10), t.inline(f.RuleID, 200), fresh, t.inline(f.Message, 1000))
		}
		for _, f := range r.Files {
			if only != "" && f.Path != only {
				continue
			}
			var spans []string
			for _, u := range f.Uncovered {
				s := strconv.Itoa(int(u[0]))
				if u[1] != u[0] {
					s += "-" + strconv.Itoa(int(u[1]))
				}
				spans = append(spans, s)
			}
			t.line("    %s: %d de %d cubiertas; sin cubrir: %s", t.path(f.Path), f.LinesCovered, f.LinesTotal, strings.Join(spans, ", "))
		}
	}
	t.close()
}

func (s *session) proposalAnalysis(ctx context.Context, base string, in analysisInput) (string, error) {
	var out proposalReports
	if err := s.get(ctx, base+"/proposals/"+strconv.Itoa(in.Proposal)+"/analysis", &out); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if in.Severity != "" || in.Level != "" || in.Security || in.New || in.Tool != "" {
		for i, r := range out.Reports {
			out.Reports[i].Findings = slices.DeleteFunc(r.Findings, func(f analysisFinding) bool {
				return in.Severity != "" && f.Severity != in.Severity || in.Level != "" && f.Level != in.Level ||
					in.Security && !f.Security || in.New && !f.New || in.Tool != "" && r.Tool != in.Tool
			})
		}
		t.line("Con filtro: debajo solo van los resultados que lo cumplen; las cuentas son las de cada informe entero.")
	}
	t.proposalReports(out, in.Path)
	return t.finish(), nil
}
