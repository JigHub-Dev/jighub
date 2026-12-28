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
	// Solo sugirió y no hay nadie más (BySuggestion) o todavía no puede y por qué (SuggesterWhy). ZoneBy aprobó así su zona.
	BySuggestion bool
	SuggesterWhy string
	ZoneBy       string
	CanDismiss   bool
	Pending      int // comentarios pendientes de quien mira: salen con su revisión
	// Lo que se acaba de intentar enviar y no se guardó, para no perderlo.
	Verdict, Body string
}
