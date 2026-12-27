package mcpsrv

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"jighub/internal/firmado"
)

// line_history: por qué cambios pasó un tramo de un archivo. Es GET …/line-history, con sus permisos y topes.

type lineHistoryInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Path    string `json:"path" jsonschema:"ruta del archivo"`
	Lines   string `json:"lines" jsonschema:"una línea (12) o un tramo (12-30) del archivo tal como está en change"`
	Change  any    `json:"change,omitempty" jsonschema:"mirar desde @N o un marcador (verde, v1.0); sin él, la punta del tronco"`
	Trunk   string `json:"trunk,omitempty" jsonschema:"otro tronco (sin él, principal); change es entonces un @N suyo"`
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
	ref, err := refArg(in.Change)
	if err != nil {
		return "", err
	}
	if ref != "" {
		q.Set("ref", ref)
	}
	if v := strings.TrimSpace(in.Trunk); v != "" {
		q.Set("trunk", v)
	}
	var d struct {
		Path    string `json:"path"`
		Tx      uint64 `json:"tx"`
		From    int    `json:"from"`
		To      int    `json:"to"`
		Changes []struct {
			Tx      uint64 `json:"tx"`
			Agent   string `json:"agent"`
			Human   string `json:"human"`
			Motive  string `json:"motive"`
			Path    string `json:"path"`
			OldPath string `json:"old_path"`
			From    int    `json:"from"`
			To      int    `json:"to"`
			Born    bool   `json:"born"`
			// RevertedChange: ese cambio es una reversión que devolvió las líneas.
			RevertedChange uint64 `json:"reverted_change"`
			MovedFrom      *struct {
				Path string `json:"path"`
				From int    `json:"from"`
				To   int    `json:"to"`
			} `json:"moved_from"`
			FormatOnly    bool `json:"format_only"`
			firmado.Otros      // en lo unido desde una propuesta
			Rows          []struct {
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
		who := t.inline(c.Junto(c.Agent), 200)
		if c.Human != "" && c.Human != c.Agent {
			who += " (de " + t.inline(c.Human, 80) + ")"
		}
		born := ""
		if c.Born {
			born = ", aquí se escribieron"
		}
		if c.RevertedChange > 0 {
			born = fmt.Sprintf(", volvieron al revertir @%d", c.RevertedChange)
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
		if m := c.MovedFrom; m != nil {
			t.line("movidas tal cual desde %s, líneas %d-%d (lo anterior es de allí)", t.path(m.Path), m.From, m.To)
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

// line_authors: la autoría línea a línea de un archivo. Es GET …/blame, con sus permisos y topes.

type lineAuthorsInput struct {
	Project        string `json:"project" jsonschema:"org/proyecto"`
	Path           string `json:"path" jsonschema:"ruta del archivo"`
	Change         any    `json:"change,omitempty" jsonschema:"mirar en @N o un marcador (verde, v1.0); sin él, la punta del tronco"`
	SkipFormatting bool   `json:"skip_formatting,omitempty" jsonschema:"saltar los cambios de solo formato que lista el proyecto"`
	Lines          string `json:"lines,omitempty" jsonschema:"solo esa línea (12) o ese tramo (12-30)"`
	textInput
}

// lineSpan lee «12» o «12-30»; sin nada, 0 y 0 (todo).
func lineSpan(v string) (from, to int, err error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0, 0, nil
	}
	a, b, both := strings.Cut(v, "-")
	from, errA := strconv.Atoi(a)
	to, errB := from, error(nil)
	if both {
		to, errB = strconv.Atoi(b)
	}
	if errA != nil || errB != nil || from < 1 || to < from {
		return 0, 0, errors.New("«lines» es una línea (12) o un tramo (12-30)")
	}
	return from, to, nil
}

func (s *session) lineAuthors(ctx context.Context, in lineAuthorsInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(in.Path) == "" {
		return "", errors.New("falta «path»")
	}
	from, to, err := lineSpan(in.Lines)
	if err != nil {
		return "", err
	}
	q := url.Values{"path": {in.Path}}
	ref, err := refArg(in.Change)
	if err != nil {
		return "", err
	}
	if ref != "" {
		q.Set("ref", ref)
	}
	if in.SkipFormatting {
		q.Set("skip_formatting", "true")
	}
	var d struct {
		Tx        uint64 `json:"tx"`
		Lines     int    `json:"lines"`
		Truncated bool   `json:"truncated"`
		Partial   bool   `json:"partial"`
		Ranges    []struct {
			From    int     `json:"from"`
			To      int     `json:"to"`
			Tx      *uint64 `json:"tx"`
			Agent   string  `json:"agent"`
			Human   string  `json:"human"`
			Motive  string  `json:"motive"`
			Skipped *uint64 `json:"skipped"`
			MovedIn *uint64 `json:"moved_in"`
			Source  string  `json:"moved_from"`
			Back    *uint64 `json:"restored_in"`
			Undid   uint64  `json:"reverted_change"`
			firmado.Otros
		} `json:"ranges"`
		Authors []struct {
			Agent string `json:"agent"`
			Lines int    `json:"lines"`
		} `json:"authors"`
	}
	if err := s.get(ctx, base+"/blame?"+q.Encode(), &d); err != nil {
		return "", err
	}
	if from > d.Lines {
		return "", fmt.Errorf("el archivo tiene %d líneas: no hay línea %d", d.Lines, from)
	}
	t := newText(ctx, in.textInput)
	t.line("Autoría en @%d, %d líneas. El motivo de un @N va la primera vez que sale.", d.Tx, d.Lines)
	t.open()
	told := map[string]bool{}
	if len(d.Authors) > 1 && from == 0 {
		shares := make([]string, len(d.Authors))
		for i, a := range d.Authors {
			shares[i] = t.inline(a.Agent, 80) + " " + strconv.Itoa(a.Lines)
		}
		t.line("Líneas por agente: %s", strings.Join(shares, ", "))
	}
	for _, r := range d.Ranges {
		if from > 0 {
			if r.To < from || r.From > to {
				continue
			}
			r.From, r.To = max(r.From, from), min(r.To, to)
		}
		if t.b.Len() >= lineHistoryOutput {
			end := d.Lines
			if from > 0 {
				end = min(to, d.Lines)
			}
			t.line("No cabe más: sigue con lines=\"%d-%d\" y change=%d.", r.From, end, d.Tx)
			break
		}
		change := "sin @N"
		if r.Tx != nil {
			change = "@" + strconv.FormatUint(*r.Tx, 10)
		}
		who := t.inline(r.Junto(r.Agent), 200)
		if r.Human != "" && r.Human != r.Agent {
			who += " (de " + t.inline(r.Human, 80) + ")"
		}
		if r.Skipped != nil {
			who += ", saltado @" + strconv.FormatUint(*r.Skipped, 10) + " por ser solo formato"
		}
		if r.MovedIn != nil {
			who += ", movido en @" + strconv.FormatUint(*r.MovedIn, 10) + " desde " + t.path(r.Source)
		}
		if r.Back != nil {
			who += ", volvió con la reversión @" + strconv.FormatUint(*r.Back, 10) + " (deshizo @" + strconv.FormatUint(r.Undid, 10) + ")"
		}
		// El mismo @N, con el mismo autor, no se vuelve a contar: un archivo repite los mismos en muchos tramos.
		if said := change + " " + who; r.Tx != nil && told[said] {
			t.line("%d-%d %s", r.From, r.To, change)
		} else {
			told[said] = true
			t.line("%d-%d %s %s: %s", r.From, r.To, change, who, t.inline(r.Motive, 200))
		}
	}
	t.close()
	if d.Truncated {
		t.line("El archivo es demasiado largo: la autoría está recortada.")
	}
	if d.Partial {
		t.line("No se terminó de seguir lo movido y lo revertido: algunas líneas pueden salir a nombre de quien las movió o revirtió. Repite en unos segundos.")
	}
	return t.finish(), nil
}
