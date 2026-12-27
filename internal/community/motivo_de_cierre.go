package community

// Motivo con que se cierra una discusión (docs/COMUNIDAD-WEB.md): lo comparten la web y la API. Quién puede cerrar no cambia.

import (
	"context"
	"errors"
	"math"

	"github.com/google/uuid"

	"jighub/internal/campoerr"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Los motivos, como se guardan y como salen por la API.
const (
	CloseResolved  = "resolved"
	CloseOutdated  = "outdated"
	CloseDuplicate = "duplicate"
)

// CloseReasonLabel es el motivo como se lee; "" si no es uno de los tres.
func CloseReasonLabel(reason string) string { return CloseReasonLabelIn(enEspanol, reason) }

// CloseReasonLabelIn es CloseReasonLabel en el idioma de ctx.
func CloseReasonLabelIn(ctx context.Context, reason string) string {
	switch reason {
	case CloseResolved:
		return textos.ComunidadDominioCierreResuelta.T(ctx)
	case CloseOutdated:
		return textos.ComunidadDominioCierreDesactualizada.T(ctx)
	case CloseDuplicate:
		return textos.ComunidadDominioCierreDuplicada.T(ctx)
	}
	return ""
}

// CheckCloseReason mira el motivo con que se va a cerrar d y devuelve lo que se guarda (SetDiscussionState). Sin motivo vale, y
// `of` solo cuenta en una duplicada: es otra discusión del proyecto que quien cierra ve. Una oculta, para quien no modera, da el
// mismo aviso que una que no existe.
func (s *Service) CheckCloseReason(ctx context.Context, d store.Discussion, reason string, of int, moderator bool) (*string, *int32, error) {
	switch reason {
	case "":
		return nil, nil, nil
	case CloseResolved, CloseOutdated:
		return &reason, nil, nil
	case CloseDuplicate:
		missing := campoerr.Con(userError{textos.ComunidadDominioDuplicadaDeCual}, campoerr.Dato{Field: "duplicate_of", Expected: "el número de otra discusión de este proyecto"}) // idioma: no
		if of <= 0 || of > math.MaxInt32 || int32(of) == d.Number {
			return nil, nil, missing
		}
		n := int32(of)
		_, visible, err := s.Original(ctx, d.ProjectID, &n, moderator)
		if err != nil {
			return nil, nil, err
		}
		if !visible {
			return nil, nil, missing
		}
		return &reason, &n, nil
	}
	return nil, nil, campoerr.Con(userError{textos.ComunidadDominioMotivoCierre}, campoerr.Dato{Field: "state_reason", Allowed: []string{CloseResolved, CloseOutdated, CloseDuplicate}})
}

// Original es la discusión de la que otra es duplicada. visible es false si no hay número, si no existe o si está oculta y quien
// mira no modera: entonces no se enlaza ni se dice su número.
func (s *Service) Original(ctx context.Context, projectID uuid.UUID, number *int32, moderator bool) (store.Discussion, bool, error) {
	if number == nil {
		return store.Discussion{}, false, nil
	}
	d, _, err := s.DiscussionByNumber(ctx, projectID, *number)
	if errors.Is(err, ErrNotFound) {
		return store.Discussion{}, false, nil
	}
	if err != nil || (d.Hidden && !moderator) {
		return store.Discussion{}, false, err
	}
	return d, true, nil
}
