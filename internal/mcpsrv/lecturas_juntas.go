package mcpsrv

// read_many: varias lecturas en una llamada. Es GET /api/v1/batch.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"

	"jighub/internal/issues"
	"jighub/internal/md"
)

type readManyInput struct {
	Reads []string `json:"reads" jsonschema:"rutas de lectura de la API desde /api/v1, con sus parámetros: /projects/acme/api/card, /projects/acme/api/file?path=go.mod, /projects/acme/api/issues/12 (hasta 10)"`
	Max   int      `json:"max_bytes,omitempty" jsonschema:"lo más que suman las respuestas, de 4096 a 262144; sin él, 65536"`
	textInput
	restInput // corte.go
}

func (s *session) readMany(ctx context.Context, in readManyInput) (string, error) {
	if len(in.Reads) == 0 {
		return "", errors.New("falta «reads», las rutas que leer")
	}
	q := url.Values{"get": in.Reads}
	if in.Max != 0 {
		q.Set("max_bytes", strconv.Itoa(in.Max))
	}
	var d struct {
		Results []struct {
			Get      string          `json:"get"`
			Code     int             `json:"status"`
			Body     json.RawMessage `json:"body"`
			Location string          `json:"location"`
			Skipped  string          `json:"skipped"`
			Size     int             `json:"size"`
		} `json:"results"`
		Truncated bool `json:"truncated"`
	}
	if err := s.get(ctx, "/api/v1/batch?"+q.Encode(), &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	t.open()
	for _, x := range d.Results {
		t.line("== %s  (%d)", t.path(x.Get), x.Code)
		switch {
		case x.Skipped == "no_cabe":
			t.line("  no cabe (%d bytes): pídela sola o sube max_bytes", x.Size)
		case x.Skipped != "":
			t.line("  no se hizo: %s", t.inline(strings.ReplaceAll(x.Skipped, "_", " "), 40))
		case x.Location != "":
			t.line("  se movió a %s", t.path(x.Location))
		default:
			body := string(x.Body)
			if !t.raw {
				body = t.visibleRead(x.Body)
			}
			t.code(body, len(body))
		}
	}
	t.close()
	return t.finish(), nil
}

// visibleRead deja en el cuerpo de una lectura lo que las herramientas sueltas (get_issue, get_proposal, read_file) enseñan de
// cada texto con formato: de «body» y del «content» de un markdown, solo lo que se ve en la web. Sin nada que cambiar, el
// cuerpo va como llegó.
func (t *text) visibleRead(raw json.RawMessage) string {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil || !t.visible(v) {
		return string(raw)
	}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if enc.Encode(v) != nil {
		return "" // sin poder escribir lo limpio, lo crudo no va
	}
	return strings.TrimSpace(out.String())
}

// visible limpia v en su sitio y dice si cambió algo.
func (t *text) visible(v any) (changed bool) {
	switch x := v.(type) {
	case []any:
		for _, e := range x {
			changed = t.visible(e) || changed
		}
	case map[string]any:
		file, _ := x["path"].(string)
		for k, e := range x {
			s, isText := e.(string)
			if !isText {
				changed = t.visible(e) || changed
				continue
			}
			if s == "" || k != "body" && (k != "content" || x["encoding"] != "utf-8" || !md.IsFile(file)) {
				continue
			}
			clean, removed, ok := issues.VisibleText(t.ctx, s)
			if !ok { // sin saber qué enseña la web no va nada
				clean, removed = "(no se pudo comprobar qué enseña la web: léelo suelto o con raw=true)", true
			}
			x[k], t.removed, changed = clean, t.removed || removed, changed || clean != s
		}
	}
	return changed
}
