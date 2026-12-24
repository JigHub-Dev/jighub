package mcpsrv

import (
	"context"
	"net/url"
	"strings"
	"time"

	"jighub/internal/declarado"
)

// releaseBrings es get_release con changes o since: qué trae la versión, para decidir si actualizar. path es el de la versión.
func (s *session) releaseBrings(ctx context.Context, in releaseGetInput, path string) (string, error) {
	q := ""
	if since := strings.TrimSpace(in.Since); since != "" {
		q = "?" + url.Values{"since": {since}}.Encode()
	}
	type ref struct {
		Number int    `json:"number"`
		Title  string `json:"title"`
	}
	// de un cambio subido con jig se dicen además quién y cuándo lo hizo en el origen
	type subido struct {
		Agent     string    `json:"agent"`
		CreatedAt time.Time `json:"created_at"`
		declarado.Campos
	}
	var v struct {
		Tag       string `json:"tag"`
		Since     string `json:"since"`
		Total     int    `json:"total"`
		Reverted  int    `json:"reverted"`
		Truncated bool   `json:"truncated"`
		Changes   []struct {
			Tx       uint64 `json:"tx"`
			Trunk    string `json:"trunk"`
			Motive   string `json:"motive"`
			Reverted bool   `json:"reverted"`
			subido
		} `json:"changes"`
		Undone []struct {
			Tx            uint64 `json:"tx"`
			Trunk         string `json:"trunk"`
			Motive        string `json:"motive"`
			UndoneBy      uint64 `json:"undone_by"`
			UndoneByTrunk string `json:"undone_by_trunk"`
			subido
		} `json:"undone"`
		Proposals []ref  `json:"proposals"`
		Issues    []ref  `json:"issues"`
		URL       string `json:"url"`
		Upgrade   struct {
			Text string `json:"text"`
		} `json:"upgrade"`
	}
	if err := s.get(ctx, path+"/changes"+q, &v); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	marca := func(s subido) string {
		if s.Estado != "declared" {
			return ""
		}
		date := ""
		if !s.CreatedAt.IsZero() {
			date = " " + s.CreatedAt.UTC().Format(time.DateOnly)
		}
		return " (" + t.path(s.Agent) + date + ")" + s.Marcas()
	}
	t.inProject(v.URL)
	since := "el principio"
	if v.Since != "" {
		since = t.inline(v.Since, 120)
	}
	t.line("%s trae desde %s: %d cambios (%d revertidos).", t.inline(v.Tag, 120), since, v.Total, v.Reverted)
	t.open()
	for _, l := range []struct {
		title string
		list  []ref
	}{{"Propuestas", v.Proposals}, {"Issues cerrados", v.Issues}} {
		if len(l.list) == 0 {
			continue
		}
		t.line("%s:", l.title)
		for i, x := range l.list {
			if t.b.Len() >= textHistoryOutput/2 {
				t.line("  … y %d más", len(l.list)-i)
				break
			}
			t.line("  #%d %s", x.Number, t.inline(x.Title, 200))
		}
	}
	if len(v.Changes) > 0 {
		t.line("Cambios:")
	}
	for i, c := range v.Changes {
		if t.b.Len() >= textHistoryOutput {
			t.line("  … y %d más", len(v.Changes)-i)
			break
		}
		gone := ""
		if c.Reverted {
			gone = " (revertido)"
		}
		t.line("  %s %s%s%s", t.inline(versionAt(c.Trunk, c.Tx), 90), t.inline(c.Motive, 200), gone, marca(c.subido))
	}
	if len(v.Undone) > 0 {
		t.line("Deshecho antes de esta versión (no está en ella):")
	}
	for i, c := range v.Undone {
		if t.b.Len() >= textHistoryOutput {
			t.line("  … y %d más", len(v.Undone)-i)
			break
		}
		t.line("  %s %s (deshecho en %s)%s", t.inline(versionAt(c.Trunk, c.Tx), 90), t.inline(c.Motive, 200), t.inline(versionAt(c.UndoneByTrunk, c.UndoneBy), 90), marca(c.subido))
	}
	if v.Upgrade.Text != "" {
		t.code(v.Upgrade.Text, 8000)
	}
	t.close()
	if v.Truncated {
		t.line("Hay más cambios de los que se cuentan.")
	}
	t.line("%s", v.URL)
	return t.finish(), nil
}
