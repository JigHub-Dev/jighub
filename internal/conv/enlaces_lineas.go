package conv

// Enlaces a líneas sin `@N`: se fijan al escribir el texto (md.PinLineLinks). Todo lo que se escribe en una conversación, venga
// de la web, la API, MCP o jh, pasa por aquí.

import (
	"context"

	"jighub/internal/antes"
	"jighub/internal/md"
	"jighub/internal/store"
)

// TipFunc dice el @N de la punta de un proyecto en un tronco ("" es principal); false si no se sabe.
type TipFunc func(ctx context.Context, p store.Project, trunk string) (uint64, bool)

// pinLines se llama antes de abrir la transacción: pregunta a jig. old es el texto que se reemplaza ("" si es nuevo).
func (s *Service) pinLines(ctx context.Context, sub Subject, body, old string) string {
	return s.pinWithin(ctx, sub, body, old, MaxBody)
}

// PinOpening es lo mismo para el texto con el que se abre un sujeto (ReadOpening).
func (s *Service) PinOpening(ctx context.Context, sub Subject, body string) string {
	return s.pinLines(ctx, sub, trimBody(body), "")
}

// PinDoc es lo mismo para un documento de la wiki (internal/wiki), con su tope de tamaño.
func (s *Service) PinDoc(ctx context.Context, sub Subject, body, old string) string {
	return s.pinWithin(ctx, sub, body, old, DocMax)
}

// pinWithin deja el texto como está si fijado ya no cabe en max.
func (s *Service) pinWithin(ctx context.Context, sub Subject, body, old string, max int) string {
	out := md.PinLineLinks(body, old, func(org, project, trunk string) (uint64, bool) {
		return s.lineTip(ctx, sub, org, project, trunk)
	})
	if len(out) > max {
		return body
	}
	return out
}

// lineTip solo contesta por un proyecto que quien escribe puede leer. El @N queda a la vista de todo el que lea el texto: en un
// proyecto público no se anota la punta de uno que no lo es.
func (s *Service) lineTip(ctx context.Context, sub Subject, org, project, trunk string) (uint64, bool) {
	if s.Tip == nil {
		return 0, false
	}
	o, ok, err := orgNamed(ctx, s.q, org)
	if err != nil || !ok {
		return 0, false
	}
	in := seeing(ctx, o.ID)
	p, err := antes.Project(in, s.q, o.ID, project)
	if err != nil {
		return 0, false
	}
	if p.ID != sub.Project.ID {
		if !CanRead(in, sub.Project.ID, p.ID) {
			return 0, false
		}
		if p.Visibility != "public" {
			own, err := s.q.ProjectByID(ctx, sub.Project.ID)
			if err != nil || own.Visibility == "public" {
				return 0, false
			}
		}
	}
	return s.Tip(in, p, trunk)
}
