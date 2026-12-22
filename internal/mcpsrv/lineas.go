package mcpsrv

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"
)

// line_history: por qué cambios pasó un tramo de un archivo. Es GET …/line-history, con sus permisos y topes.

type lineHistoryInput struct {
	Project string `json:"project" jsonschema:"organización/proyecto"`
	Path    string `json:"path" jsonschema:"ruta del archivo"`
	Lines   string `json:"lines" jsonschema:"una línea (12) o un tramo (12-30) del archivo tal como está en change"`
	Change  uint64 `json:"change,omitempty" jsonschema:"mirar desde @N; sin él, la punta del tronco"`
	textInput
}

// lineHistoryOutput son los bytes que caben en una respuesta; lo que no, se pide con change y lines.
const lineHistoryOutput = 30_000

func (s *session) lineHistory(ctx context.Context, in lineHistoryInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(in.Path) == "" || strings.TrimSpace(in.Lines) == "" {
		return "", errors.New("faltan «path» y «lines» (12 o 12-30)")
	}
	q := url.Values{"path": {in.Path}, "lines": {strings.TrimSpace(in.Lines)}}
	if in.Change > 0 {
		q.Set("ref", strconv.FormatUint(in.Change, 10))
	}
	var d struct {
		Path    string `json:"path"`
		Tx      uint64 `json:"tx"`
		From    int    `json:"from"`
		To      int    `json:"to"`
		Changes []struct {
			Tx         uint64 `json:"tx"`
			Agent      string `json:"agent"`
			Human      string `json:"human"`
			Motive     string `json:"motive"`
			Path       string `json:"path"`
			OldPath    string `json:"old_path"`
			From       int    `json:"from"`
			To         int    `json:"to"`
			Born       bool   `json:"born"`
			FormatOnly bool   `json:"format_only"`
			Rows       []struct {
				Kind string `json:"kind"`
				Text string `json:"text"`
			} `json:"rows"`
			MoreRows int `json:"more_rows"`
		} `json:"changes"`
		Why  string `json:"why"`
		Next *struct {
			Ref   uint64 `json:"ref"`
			Path  string `json:"path"`
			Lines string `json:"lines"`
		} `json:"next"`
	}
	if err := s.get(ctx, base+"/line-history?"+q.Encode(), &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	t.line("Líneas %d-%d en @%d. Cambios que las tocaron, del más nuevo al más viejo: %d", d.From, d.To, d.Tx, len(d.Changes))
	for i, c := range d.Changes {
		if i > 0 && t.b.Len() >= lineHistoryOutput {
			t.line("\nPor el tamaño de la respuesta faltan %d cambios: repite con change=%d y menos líneas.", len(d.Changes)-i, c.Tx)
			break
		}
		who := t.inline(c.Agent, 80)
		if c.Human != "" {
			who += " (de " + t.inline(c.Human, 80) + ")"
		}
		born := ""
		if c.Born {
			born = ", aquí se escribieron"
		}
		if c.FormatOnly {
			born += ", listado como solo formato"
		}
		t.line("\n@%d por %s, líneas %d-%d%s", c.Tx, who, c.From, c.To, born)
		t.open()
		t.line("motivo: %s", t.inline(c.Motive, 400))
		t.line("archivo: %s", t.path(c.Path))
		if c.OldPath != "" {
			t.line("renombrado desde %s", t.path(c.OldPath))
		}
		for _, row := range c.Rows {
			if t.b.Len() >= lineHistoryOutput {
				t.line("(diff cortado por tamaño)")
				break
			}
			sign := " "
			switch row.Kind {
			case "add":
				sign = "+"
			case "del":
				sign = "-"
			}
			t.line("%s%s", sign, clip(t.path(row.Text), 200))
		}
		if c.MoreRows > 0 {
			t.line("(%d filas más en el diff de @%d)", c.MoreRows, c.Tx)
		}
		t.close()
	}
	t.line("\n%s", d.Why)
	if n := d.Next; n != nil {
		t.line("Para seguir: change=%d, path=%q, lines=%q.", n.Ref, n.Path, n.Lines)
	}
	return t.finish(), nil
}
