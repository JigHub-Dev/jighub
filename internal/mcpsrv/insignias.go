package mcpsrv

// Las insignias que se publican a mano, sobre …/badges/publication de la API. Publicar y crear la clave no están aquí: son de
// una persona (Ajustes del proyecto o `jh proyecto insignia publicar`).

import (
	"context"
	"errors"
	"net/http"
)

type retireBadgeInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Badge   string `json:"badge" jsonschema:"cobertura, propuestas o verde; clave anula la clave de insignias (deja de valer en las que la llevan)"`
}

func (s *session) publishedBadges(ctx context.Context, in outreachInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var d struct {
		Public bool `json:"public"`
		Badges []struct {
			Badge     string `json:"badge"`
			Published bool   `json:"published"`
			Markdown  string `json:"markdown"`
		} `json:"badges"`
	}
	if err := s.get(ctx, base+"/badges/publication", &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	for _, b := range d.Badges {
		if !b.Published {
			t.line("- %s: sin publicar", t.inline(b.Badge, 20))
			continue
		}
		t.line("- %s: publicada", t.inline(b.Badge, 20))
		t.indented(b.Markdown, 600)
	}
	if !d.Public {
		t.line("El proyecto no es público: una publicada pide sesión con permiso o la clave de insignias.")
	}
	t.line("Publicar una la enciende una persona, en los ajustes del proyecto.")
	return t.finish(), nil
}

func (s *session) retireBadge(ctx context.Context, in retireBadgeInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	// La clave la crea una persona; anularla solo cierra.
	if in.Badge == "clave" {
		if err := s.call(ctx, http.MethodDelete, base+"/badges/key", nil, nil); err != nil {
			return "", err
		}
		return s.dice("Clave de insignias anulada. Crear otra es de una persona."), nil
	}
	if in.Badge != "cobertura" && in.Badge != "propuestas" && in.Badge != "verde" {
		return "", errors.New("«badge» es cobertura, propuestas, verde o clave")
	}
	body := map[string]any{"badge": in.Badge, "published": false}
	if err := s.call(ctx, http.MethodPut, base+"/badges/publication", body, nil); err != nil {
		return "", err
	}
	return s.dice("Insignia retirada: ya no se sirve."), nil
}
