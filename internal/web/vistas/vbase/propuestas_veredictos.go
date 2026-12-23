package vbase

import (
	"jighub/internal/proposals"
)

// PropRevision es la revisión de una propuesta en su página.
type PropRevision struct {
	State       proposals.ReviewState
	CanReview   bool // puede dejar un veredicto
	OnlyComment bool // es suya: solo comentar
	NoApprove   bool // puso algo en ella: sin visto bueno
	CanDismiss  bool
	Pending     int // comentarios pendientes de quien mira: salen con su revisión
	// Lo que se acaba de intentar enviar y no se guardó, para no perderlo.
	Verdict, Body string
}
