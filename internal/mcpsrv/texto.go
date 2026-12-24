package mcpsrv

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"jighub/internal/firmado"
)

// text_history: en qué cambios se añadió o se quitó un texto. Es GET …/text-history, con sus permisos y topes.

type textHistoryInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Text    string `json:"text" jsonschema:"texto exacto (distingue mayúsculas), de 3 caracteres a 40 líneas"`
	Path    string `json:"path,omitempty" jsonschema:"carpeta o archivo (aunque ya no exista); sin él, todo el proyecto"`
	Change  any    `json:"change,omitempty" jsonschema:"mirar hacia atrás desde @N o un marcador (verde, v1.0); sin él, la punta del tronco"`
	Regex   bool   `json:"regex,omitempty" jsonschema:"text es una expresión regular RE2"`
	Agent   string `json:"agent,omitempty" jsonschema:"solo los cambios de ese agente"`
	Since   string `json:"since,omitempty" jsonschema:"solo desde ese día, AAAA-MM-DD"`
	Until   string `json:"until,omitempty" jsonschema:"solo hasta ese día, incluido, AAAA-MM-DD"`
	Trunk   string `json:"trunk,omitempty" jsonschema:"buscar en la historia de ese tronco de versión (change es entonces un @N suyo)"`
	textInput
}

// textHistoryOutput son los bytes que caben en una respuesta; lo que no, se pide con change.
const textHistoryOutput = 30_000

func (s *session) textHistory(ctx context.Context, in textHistoryInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(in.Text) == "" {
		return "", errors.New("falta «text»")
	}
	q := url.Values{"q": {in.Text}}
	if in.Path != "" {
		q.Set("path", in.Path)
	}
	if in.Regex {
		q.Set("regex", "true")
	}
	ref, err := refArg(in.Change)
	if err != nil {
		return "", err
	}
	if ref != "" {
		q.Set("ref", ref)
	}
	if in.Trunk != "" {
		q.Set("trunk", in.Trunk)
	}
	for k, v := range map[string]string{"agent": in.Agent, "since": in.Since, "until": in.Until} {
		if v != "" {
			q.Set(k, v)
		}
	}
	var d struct {
		Tx      uint64 `json:"tx"`
		Looked  int    `json:"looked"`
		Changes []struct {
			Tx     uint64 `json:"tx"`
			Agent  string `json:"agent"`
			Human  string `json:"human"`
			Motive string `json:"motive"`
			Effect string `json:"effect"`
			Files  []struct {
				Path  string `json:"path"`
				Lines []struct {
					Kind string `json:"kind"`
					Text string `json:"text"`
				} `json:"lines"`
				MoreLines int `json:"more_lines"`
			} `json:"files"`
			MoreFiles     int `json:"more_files"`
			firmado.Otros     // en lo unido desde una propuesta
		} `json:"changes"`
		Why        string   `json:"why"`
		Unread     []uint64 `json:"unread"`
		UnreadMore int      `json:"unread_more"`
		Next       *struct {
			Ref  uint64 `json:"ref"`
			Path string `json:"path"`
		} `json:"next"`
	}
	if err := s.get(ctx, base+"/text-history?"+q.Encode(), &d); err != nil {
		return "", err
	}
	effects := map[string]string{"added": "lo añadió", "removed": "lo quitó", "moved": "lo movió"}
	t := newText(ctx, in.textInput)
	t.line("Desde @%d, %d cambios mirados; añadieron, quitaron o movieron el texto: %d, del más nuevo al más viejo.", d.Tx, d.Looked, len(d.Changes))
	for i, c := range d.Changes {
		if i > 0 && t.b.Len() >= textHistoryOutput {
			t.line("\nPor el tamaño de la respuesta faltan %d cambios: repite con change=%d.", len(d.Changes)-i, c.Tx)
			break
		}
		who := t.inline(c.Junto(c.Agent), 200)
		if c.Human != "" && c.Human != c.Agent {
			who += " (de " + t.inline(c.Human, 80) + ")"
		}
		t.line("\n@%d por %s: %s", c.Tx, who, effects[c.Effect])
		t.open()
		t.line("motivo: %s", t.inline(c.Motive, 400))
		for _, f := range c.Files {
			if t.b.Len() >= textHistoryOutput {
				t.line("(cortado por tamaño)")
				break
			}
			t.line("archivo: %s", t.path(f.Path))
			for _, l := range f.Lines {
				sign := "+"
				if l.Kind == "del" {
					sign = "-"
				}
				t.line("%s%s", sign, clip(t.path(l.Text), 200))
			}
			if f.MoreLines > 0 {
				t.line("(%d líneas más en el diff de @%d)", f.MoreLines, c.Tx)
			}
		}
		if c.MoreFiles > 0 {
			t.line("(%d archivos más)", c.MoreFiles)
		}
		t.close()
	}
	t.line("\n%s", d.Why)
	if len(d.Unread) > 0 {
		t.line("Con archivos demasiado grandes para leerlos (pueden faltar resultados): %v", d.Unread)
		if d.UnreadMore > 0 {
			t.line("(y %d cambios más con archivos así)", d.UnreadMore)
		}
	}
	if n := d.Next; n != nil {
		t.line("Para seguir: change=%d, path=%q.", n.Ref, n.Path)
	}
	return t.finish(), nil
}
