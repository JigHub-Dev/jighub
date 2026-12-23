package audit

import "context"

// ProposalLandedUnmarked: el cambio de una propuesta entró en el tronco y jighub no pudo marcarla como unida (falló la base o se
// cerró a la vez). Lleva lo mismo que ProposalMerged, sin dar la propuesta por unida.
const ProposalLandedUnmarked = "proposal.landed_unmarked"

// ProposalAutoMergeOn y Off: se dejó pedida la unión de una propuesta «cuando pase», o se quitó sin unirla (cancelada a mano o
// desactivada porque ya no podía cumplirse, con su motivo).
const (
	ProposalAutoMergeOn  = "proposal.automerge_on"
	ProposalAutoMergeOff = "proposal.automerge_off"
)

// Los veredictos de una propuesta (visto bueno, pedir cambios o comentar), retirarlos, descartarlos y los ajustes de revisión del
// proyecto.
const (
	ProposalVerdict          = "proposal.verdict"
	ProposalVerdictWithdrawn = "proposal.verdict_withdrawn"
	ProposalVerdictDismissed = "proposal.verdict_dismissed"
	ProposalReviewSettings   = "proposal.review_settings"
)

// ReviewWithdrawn: alguien retiró su visto bueno de un cambio ya entrado.
const ReviewWithdrawn = "review.withdrawn"

type ipKey struct{}

// WithIP deja en el contexto la dirección de la petición, para lo que un servicio anota por ella sin recibirla.
func WithIP(ctx context.Context, ip string) context.Context {
	return context.WithValue(ctx, ipKey{}, ip)
}

// IPFrom devuelve esa dirección; vacía si nadie la dejó.
func IPFrom(ctx context.Context) string {
	ip, _ := ctx.Value(ipKey{}).(string)
	return ip
}
