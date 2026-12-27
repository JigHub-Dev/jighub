package mcpsrv

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// what_was_tried: qué se intentó y no funcionó, antes de repetirlo. Es GET …/attempts, con sus permisos.

type whatWasTriedInput struct {
	Project string   `json:"project" jsonschema:"org/proyecto"`
	Paths   []string `json:"paths,omitempty" jsonschema:"archivos que vas a tocar, hasta 20"`
	Topic   string   `json:"topic,omitempty" jsonschema:"palabras del título o el motivo"`
	Trunk   string   `json:"trunk,omitempty" jsonschema:"tronco de una versión; sin él, principal"`
	Limit   int      `json:"limit,omitempty" jsonschema:"de 1 a 40; sin él, 20"`
	textInput
}

var attemptLabels = map[string]string{"reverted": "Revertido", "held": "Señalado sin revertir", "rejected": "Propuesta cerrada sin unir"}

func (s *session) whatWasTried(ctx context.Context, in whatWasTriedInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	q := url.Values{}
	for _, p := range in.Paths {
		q.Add("path", p)
	}
	if in.Topic != "" {
		q.Set("q", in.Topic)
	}
	if in.Trunk != "" {
		q.Set("trunk", in.Trunk)
	}
	if in.Limit != 0 {
		q.Set("limit", strconv.Itoa(in.Limit))
	}
	var d struct {
		Attempts []struct {
			Kind   string    `json:"kind"`
			Ref    string    `json:"ref"`
			Title  string    `json:"title"`
			Reason string    `json:"reason"`
			Author string    `json:"author"`
			Date   time.Time `json:"date"`
			Paths  []string  `json:"paths"`
		} `json:"attempts"`
	}
	if err := s.get(ctx, base+"/attempts?"+q.Encode(), &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(d.Attempts) == 0 {
		t.line("Nada revertido, señalado ni cerrado sin unir que puedas ver con eso. No quiere decir que nadie lo haya probado.")
		return t.finish(), nil
	}
	t.line("Intentos que no quedaron: %d, lo más nuevo primero.", len(d.Attempts))
	t.foreign(func() {
		for _, a := range d.Attempts {
			t.line("%s %s (%s, %s): %s", attemptLabels[a.Kind], t.inline(a.Ref, 80), t.inline(a.Author, 80), day(a.Date), t.inline(a.Title, 200))
			t.line("  %s", t.inline(a.Reason, 600))
			if len(a.Paths) > 0 {
				t.line("  en %s", t.inline(strings.Join(a.Paths, ", "), 300))
			}
		}
	})
	return t.finish(), nil
}
