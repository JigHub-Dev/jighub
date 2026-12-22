package conv

import (
	"context"

	"jighub/internal/store"
)

// Opening es la descripción con la que se abre un sujeto, ya leída: leerla puede salir del proceso y no va dentro de la
// transacción.
type Opening struct {
	body string
	refs *reading
}

// ReadOpening lee la descripción tal como se va a guardar (recortada, como en SetDescription), antes de crear nada.
func ReadOpening(ctx context.Context, body string) (Opening, error) {
	body = trimBody(body)
	if len(body) > MaxBody {
		return Opening{}, ErrTooLong
	}
	refs, err := read(ctx, "", body)
	if err != nil {
		return Opening{}, err
	}
	return Opening{body, refs}, nil
}

// OpenIn deja, en la transacción de q que crea el sujeto, suscrito a quien lo abre y escrita la descripción: el sujeto no
// existe sin ella. No cobra: el texto se cobra al crear el sujeto. Un sujeto nuevo no tiene bloqueo ni texto anterior.
func (s *Service) OpenIn(ctx context.Context, q *store.Queries, sub Subject, actor Actor, o Opening) error {
	return s.openIn(ctx, q, sub, actor, o, map[string]bool{})
}

// openIn es OpenIn; prev son las referencias que ya avisaron y no vuelven a avisar.
func (s *Service) openIn(ctx context.Context, q *store.Queries, sub Subject, actor Actor, o Opening, prev map[string]bool) error {
	if err := s.subjectOK(sub); err != nil {
		return err
	}
	if actor.UserID != nil {
		if err := s.autoSubscribe(ctx, q, sub, *actor.UserID, ReasonAuthor); err != nil {
			return err
		}
	}
	d, err := q.EnsureDescription(ctx, store.EnsureDescriptionParams{ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
	if err != nil || o.body == "" {
		return err
	}
	d, err = q.UpdateDescription(ctx, store.UpdateDescriptionParams{ID: d.ID, Body: o.body, AuthorKind: actor.Kind, AuthorID: actor.UserID, AuthorName: actor.Name})
	if err != nil {
		return err
	}
	if err := s.event(ctx, q, sub, actor, "described", map[string]any{"first": true}); err != nil {
		return err
	}
	return s.afterWrite(ctx, q, sub, d, actor, o.body, prev, o.refs)
}
