package mcpsrv

// org_awaiting_reply: lo que espera respuesta en los proyectos de una organización que quien llama mantiene. Los títulos y los
// nombres son texto ajeno.

import (
	"context"
	"strconv"
	"time"
)

type orgAwaitingInput struct {
	Org  string `json:"org" jsonschema:"organización (nombre corto)"`
	Days int    `json:"days,omitempty" jsonschema:"desde hace más de cuántos días, de 1 a 365; por defecto 7"`
	textInput
}

func (s *session) orgAwaitingReply(ctx context.Context, in orgAwaitingInput) (string, error) {
	base, err := orgPath(in.Org)
	if err != nil {
		return "", err
	}
	path := base + "/awaiting-reply"
	if in.Days > 0 {
		path += "?days=" + strconv.Itoa(in.Days)
	}
	var d struct {
		Days int  `json:"days"`
		More bool `json:"more"`
		Data []struct {
			Project string    `json:"project"`
			Reason  string    `json:"reason"`
			Kind    string    `json:"kind"`
			Number  int       `json:"number"`
			Title   string    `json:"title"`
			Author  string    `json:"author"`
			Since   time.Time `json:"since"`
			URL     string    `json:"url"`
		} `json:"data"`
	}
	if err := s.get(ctx, path, &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(d.Data) == 0 {
		t.line("Nada espera respuesta desde hace más de %d días en los proyectos que mantienes.", d.Days)
		return t.finish(), nil
	}
	for _, x := range d.Data {
		cosa := x.Kind
		if x.Number > 0 {
			cosa += " " + strconv.Itoa(x.Number)
		}
		t.line("%s · %s · %s · desde %s · %s", t.inline(x.Project, 200), cosa, awaitingReasons[x.Reason], x.Since.UTC().Format("2006-01-02"), x.URL)
		t.open()
		if x.Author == "" {
			t.line("%s", t.inline(x.Title, 200))
		} else {
			t.line("%s (de %s)", t.inline(x.Title, 200), t.inline(x.Author, 80))
		}
		t.close()
	}
	if d.More {
		t.line("(hay más: sube days para ver solo lo más antiguo)")
	}
	return t.finish(), nil
}
