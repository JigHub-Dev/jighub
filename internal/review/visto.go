package review

import (
	"context"

	"jighub/internal/conv"
)

// Por qué ApproveIfFits no dejó visto bueno.
const (
	SkipAlready = "already" // ya tenía el suyo
	SkipOwn     = "own"     // es en parte suyo: lo da otra persona
	SkipConcern = "concern" // tiene un reparo abierto: se resuelve antes
)

// ApproveIfFits deja el visto bueno de actor en @tx si la norma lo admite y no hay nada que mirar antes; es el de «dar por visto»
// un pedido entero. Con skip vacío y sin error, quedó dado ahora.
func (s *Service) ApproveIfFits(ctx context.Context, p conv.Project, jigdProject string, tx uint64, actor conv.Actor) (skip string, err error) {
	given, err := s.List(ctx, p, tx)
	if err != nil {
		return "", err
	}
	for _, r := range given {
		if r.State == "concern" && r.Open {
			return SkipConcern, nil
		}
		if r.State == "ok" && r.WithdrawnAt == nil && r.ReviewerID != nil && actor.UserID != nil && *r.ReviewerID == *actor.UserID {
			return SkipAlready, nil
		}
	}
	own, err := s.OwnChange(ctx, p, tx, actor)
	if err != nil {
		return "", err
	}
	if own {
		return SkipOwn, nil
	}
	_, err = s.Add(ctx, p, jigdProject, tx, actor, "ok", "")
	return "", err
}
