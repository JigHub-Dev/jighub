package mcpsrv

// line_mentions: qué conversaciones abiertas enlazan líneas de un archivo (internal/api/enlaces_lineas.go).

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"
)

type lineMentionsInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Path    string `json:"path" jsonschema:"un archivo de texto del proyecto"`
	Lines   string `json:"lines,omitempty" jsonschema:"solo las que tocan esas líneas: 12 o 12-30"`
	Change  int    `json:"change,omitempty" jsonschema:"el @N desde el que se mira; sin él, la punta"`
	Trunk   string `json:"trunk,omitempty" jsonschema:"otro tronco que principal"`
	textInput
}

var lineMentionKinds = map[string]string{"issue": "issue", "proposal": "propuesta", "discussion": "discusión", "change": "sin resolver en"}

func (s *session) lineMentions(ctx context.Context, in lineMentionsInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(in.Path) == "" {
		return "", errors.New("falta «path», la ruta de un archivo")
	}
	q := url.Values{"path": {in.Path}}
	ref, err := refArg(in.Change)
	if err != nil {
		return "", err
	}
	if ref != "" {
		q.Set("ref", ref)
	}
	if v := strings.TrimSpace(in.Lines); v != "" {
		q.Set("lines", v)
	}
	if v := strings.TrimSpace(in.Trunk); v != "" {
		q.Set("trunk", v)
	}
	var out struct {
		Tx       uint64 `json:"tx"`
		More     bool   `json:"more"`
		Mentions []struct {
			Kind        string `json:"kind"`
			FormerPath  string `json:"former_path"`
			Number      int    `json:"number"`
			Title       string `json:"title"`
			Author      string `json:"author"`
			RefTx       uint64 `json:"ref_tx"`
			From        int    `json:"from"`
			To          int    `json:"to"`
			CurrentFrom int    `json:"current_from"`
			CurrentTo   int    `json:"current_to"`
			Gone        bool   `json:"gone"`
		} `json:"mentions"`
	}
	if err := s.get(ctx, base+"/line-mentions?"+q.Encode(), &out); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(out.Mentions) == 0 {
		t.line("Ninguna conversación abierta enlaza esas líneas (en @%d). Solo cuentan los textos que las enlazan.", out.Tx)
		return t.finish(), nil
	}
	t.line("Conversaciones abiertas que enlazan %s, con las líneas como están en @%d:", t.inline(in.Path, 200), out.Tx)
	tramo := func(from, to int) string {
		if from == to {
			return strconv.Itoa(from)
		}
		return strconv.Itoa(from) + "-" + strconv.Itoa(to)
	}
	t.open() // títulos y nombres de otros
	for _, m := range out.Mentions {
		where := "líneas que ya no están así"
		switch {
		case m.CurrentFrom > 0:
			where = "líneas " + tramo(m.CurrentFrom, m.CurrentTo)
		case !m.Gone:
			where = "líneas " + tramo(m.From, m.To) + " de entonces"
		}
		cited := ""
		if m.RefTx > 0 {
			cited = " (enlazadas en @" + strconv.FormatUint(m.RefTx, 10) + ")"
		}
		if m.FormerPath != "" {
			cited += " (como " + t.inline(m.FormerPath, 200) + ")"
		}
		sign := "#"
		if m.Kind == "change" {
			sign = "@"
		}
		t.line("%s %s%d · %s%s · %s: %s", lineMentionKinds[m.Kind], sign, m.Number, where, cited, t.inline(m.Author, 80), t.inline(m.Title, 200))
	}
	t.close()
	if out.More {
		t.line("Hay más textos que los que se miran: salen los escritos hace menos.")
	}
	t.line("Para leerlas: get_issue, get_review (propuesta o cambio) o get_discussion. El código de esas líneas: read_file.")
	return t.finish(), nil
}
