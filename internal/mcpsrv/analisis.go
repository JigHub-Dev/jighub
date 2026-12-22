package mcpsrv

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"
)

// Herramientas de resultados de análisis (docs/diseno/RESULTADOS-DE-ANALISIS.md), sobre las rutas …/analysis de la API. Todo
// lo que dice un informe lo escribió quien lo envió: va entre las marcas de texto ajeno.

type analysisInput struct {
	Project  string `json:"project" jsonschema:"organización/proyecto"`
	Path     string `json:"path,omitempty" jsonschema:"solo ese archivo"`
	Tx       uint64 `json:"tx,omitempty" jsonschema:"los informes de ese @N; sin él, los vigentes"`
	State    string `json:"state,omitempty" jsonschema:"open (por defecto), dismissed o all"`
	Coverage bool   `json:"coverage,omitempty" jsonschema:"true: la cobertura por archivo en vez de los resultados; con path, las líneas sin cubrir"`
	Cursor   string `json:"cursor,omitempty" jsonschema:"para seguir donde quedó la respuesta anterior"`
	textInput
}

type analysisFinding struct {
	ID        string `json:"id"`
	State     string `json:"state"`
	Tx        uint64 `json:"tx"`
	Tool      string `json:"tool"`
	RuleID    string `json:"rule_id"`
	Help      string `json:"help"`
	Level     string `json:"level"`
	Severity  string `json:"severity"`
	Path      string `json:"path"`
	Line      int    `json:"line"`
	Message   string `json:"message"`
	Dismissed *struct {
		By     string `json:"by"`
		Reason string `json:"reason"`
	} `json:"dismissed"`
}

type analysisFile struct {
	Tx        uint64   `json:"tx"`
	Path      string   `json:"path"`
	Total     int      `json:"lines_total"`
	Covered   int      `json:"lines_covered"`
	Uncovered [][2]int `json:"uncovered"`
}

func (s *session) analysisResults(ctx context.Context, in analysisInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	base += "/analysis"
	t := newText(ctx, in.textInput)
	q := url.Values{"limit": {"30"}}
	if in.Cursor != "" {
		q.Set("cursor", in.Cursor)
	}
	if in.Path != "" {
		q.Set("path", in.Path)
	}
	if in.Tx > 0 {
		q.Set("tx", strconv.FormatUint(in.Tx, 10))
	}

	if in.Coverage {
		var files page[analysisFile]
		if err := s.get(ctx, base+"/coverage?"+q.Encode(), &files); err != nil {
			return "", err
		}
		if len(files.Data) == 0 {
			t.line("Sin cobertura para eso.")
			return t.finish(), nil
		}
		t.open()
		for _, f := range files.Data {
			t.line("- %s: %d de %d líneas cubiertas (@%d)", t.path(f.Path), f.Covered, f.Total, f.Tx)
			var gaps []string
			for _, g := range f.Uncovered {
				if g[0] == g[1] {
					gaps = append(gaps, strconv.Itoa(g[0]))
				} else {
					gaps = append(gaps, strconv.Itoa(g[0])+"-"+strconv.Itoa(g[1]))
				}
			}
			if len(gaps) > 0 {
				t.line("  sin cubrir: %s", clip(strings.Join(gaps, ", "), 2000))
			}
		}
		t.close()
		depMore(t, files.Next)
		return t.finish(), nil
	}

	if in.State != "" {
		q.Set("state", in.State)
	}
	var found page[analysisFinding]
	if err := s.get(ctx, base+"/findings?"+q.Encode(), &found); err != nil {
		return "", err
	}
	if len(found.Data) == 0 {
		t.line("Ningún resultado.")
		return t.finish(), nil
	}
	t.open()
	for _, f := range found.Data {
		severity := f.Severity
		if severity == "" {
			severity = f.Level
		}
		where := "sin archivo"
		if f.Path != "" {
			where = t.path(f.Path) + ":" + strconv.Itoa(f.Line)
		}
		t.line("- [%s] %s (@%d) · %s %s · resultado %s (%s)", t.inline(severity, 20), where, f.Tx, t.inline(f.Tool, 80),
			t.inline(f.RuleID, 200), t.inline(f.ID, 40), t.inline(f.State, 20))
		t.line("  %s", t.inline(f.Message, 600))
		if f.Help != "" {
			t.line("  regla: %s", t.inline(f.Help, 300))
		}
		if d := f.Dismissed; d != nil {
			t.line("  descartado por %s: %s", orDash(t.inline(d.By, 80)), t.inline(d.Reason, 500))
		}
	}
	t.close()
	depMore(t, found.Next)
	return t.finish(), nil
}

type analysisTriageInput struct {
	Project string `json:"project" jsonschema:"organización/proyecto"`
	Finding string `json:"finding" jsonschema:"id del resultado, tal como sale en analysis_results"`
	Action  string `json:"action" jsonschema:"dismiss (descartar) o reopen (reabrir)"`
	Reason  string `json:"reason,omitempty" jsonschema:"con dismiss: por qué no hay que arreglarlo, hasta 500 caracteres"`
}

func (s *session) triageAnalysisFinding(ctx context.Context, in analysisTriageInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	id := strings.TrimSpace(in.Finding)
	if id == "" || id == "." || id == ".." || strings.ContainsAny(id, "/?#%") {
		return "", errors.New("«finding» es el id que sale en analysis_results")
	}
	path := base + "/analysis/findings/" + url.PathEscape(id)
	switch in.Action {
	case "dismiss":
		if strings.TrimSpace(in.Reason) == "" {
			return "", errors.New("descartar pide «reason»")
		}
		if err := s.post(ctx, path+"/dismiss", map[string]string{"reason": in.Reason}, nil); err != nil {
			return "", err
		}
		return "Resultado descartado. Queda con tu motivo y en la auditoría.", nil
	case "reopen":
		if err := s.post(ctx, path+"/reopen", nil, nil); err != nil {
			return "", err
		}
		return "Resultado reabierto.", nil
	}
	return "", errors.New("«action» es dismiss o reopen")
}
