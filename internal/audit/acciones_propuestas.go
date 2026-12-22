package audit

import "context"

// ProposalLandedUnmarked: el cambio de una propuesta entró en el tronco y jighub no pudo marcarla como unida (falló la base o se
// cerró a la vez). Lleva lo mismo que ProposalMerged, sin dar la propuesta por unida.
const ProposalLandedUnmarked = "proposal.landed_unmarked"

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
