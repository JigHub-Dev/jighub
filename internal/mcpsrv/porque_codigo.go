package mcpsrv

// why_code: las fuentes de «¿por qué esto es así?» (internal/api/porque_codigo.go).

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type whyCodeInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Path    string `json:"path" jsonschema:"un archivo del proyecto"`
	Lines   string `json:"lines,omitempty" jsonschema:"12 o 10-20; sin lines ni symbol, el archivo entero"`
	Symbol  string `json:"symbol,omitempty" jsonschema:"una función o un tipo del archivo"`
	Trunk   string `json:"trunk,omitempty" jsonschema:"otro tronco que principal"`
	At      string `json:"at,omitempty" jsonschema:"el @N que se mira o un marcador; sin él, la punta"`
	textInput
}

var whyRelations = map[string]string{"wrote_lines": "escribió las líneas", "cites_lines": "cita las líneas",
	"linked": "enlazado de su cambio", "touched_file": "tocó el archivo", "mentions": "lo nombra"}

func (s *session) whyCode(ctx context.Context, in whyCodeInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(in.Path) == "" {
		return "", errors.New("falta «path», la ruta de un archivo")
	}
	q := url.Values{"path": {in.Path}}
	for k, v := range map[string]string{"lines": in.Lines, "symbol": in.Symbol, "at": in.At} {
		if v = strings.TrimSpace(v); v != "" {
			q.Set(k, v)
		}
	}
	trunkQuery(q, in.Trunk)
	var out struct {
		Path     string `json:"path"`
		FromLine int    `json:"from_line"`
		ToLine   int    `json:"to_line"`
		Symbol   string `json:"symbol"`
		At       string `json:"at"`
		Sources  []struct {
			Relation string    `json:"relation"`
			Ref      string    `json:"ref"`
			Title    string    `json:"title"`
			Text     string    `json:"text"`
			Author   string    `json:"author"`
			Date     time.Time `json:"date"`
			FromLine int       `json:"from_line"`
			ToLine   int       `json:"to_line"`
			URL      string    `json:"url"`
		} `json:"sources"`
		Partial []string `json:"partial"`
	}
	if err := s.get(ctx, base+"/why?"+q.Encode(), &out); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	t.onTrunk(in.Trunk)
	lines := func(from, to int) string {
		if from == 0 {
			return ""
		}
		return " líneas " + strconv.Itoa(from) + "-" + strconv.Itoa(to)
	}
	what := t.path(out.Path) + lines(out.FromLine, out.ToLine)
	if out.Symbol != "" {
		what += " (" + t.inline(out.Symbol, 200) + ")"
	}
	if len(out.Sources) == 0 {
		t.line("No hay fuentes que expliquen %s en %s. No inventes el motivo.", what, out.At)
	} else {
		t.line("%d fuentes sobre %s en %s. jighub no contesta: responde tú a partir de ellas y cita su referencia.", len(out.Sources), what, out.At)
		t.foreign(func() {
			for _, f := range out.Sources {
				t.line("[%s] %s %s", whyRelations[f.Relation], t.inline(f.Ref, 300), t.inline(f.Title, 200))
				meta := t.inline(f.Author, 80)
				if !f.Date.IsZero() {
					meta = strings.TrimSpace(meta + " " + f.Date.UTC().Format(time.DateOnly))
				}
				if meta = strings.TrimSpace(meta + lines(f.FromLine, f.ToLine)); meta != "" {
					t.line("  %s", meta)
				}
				t.indented(t.inline(f.Text, 600), 600)
				t.line("  %s", t.path(f.URL))
			}
		})
	}
	if len(out.Partial) > 0 {
		t.line("No se miró entero: %s.", t.inline(strings.Join(out.Partial, ", "), 200))
	}
	return t.finish(), nil
}
