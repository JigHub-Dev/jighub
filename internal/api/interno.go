package api

import (
	"context"
	"time"

	"jighub/internal/authz"
	"jighub/internal/tokens"
	"jighub/internal/tope"
)

// El servidor MCP (internal/mcpsrv) usa jighub a través de estas mismas rutas: así sus herramientas tienen los permisos,
// el archivado, el alcance de los agentes, el cupo por organización y la auditoría de la API sin repetirlos. Autentica y
// cuenta la petición MCP una sola vez y sus llamadas internas no vuelven a gastar el cupo del token.

type internalKey struct{}

type internalCaller struct {
	pr tokens.Principal
	ip string
}

// Internal marca una petición hecha desde dentro del proceso en nombre de quien ya se autenticó. La marca va en el
// contexto: ninguna petición de fuera puede ponerla.
func Internal(ctx context.Context, pr tokens.Principal, ip string) context.Context {
	// Las llamadas de MCP no pasan por el servidor web: la red de quien llama se anota aquí (authz/redes.go).
	if !authz.HasOrigin(ctx) {
		ctx = authz.WithOrigin(ctx, ip)
	}
	authz.Identify(ctx, pr.Actor.ID)
	return context.WithValue(ctx, internalKey{}, internalCaller{pr, ip})
}

// Charge deja en el contexto la cuenta a la que se le cuenta lo que pida quien lleva el token (ver tope.Who).
func (a *API) Charge(ctx context.Context, pr tokens.Principal) context.Context {
	ctx = authz.WithActor(ctx, func() authz.Actor { return pr.Actor })
	who, _ := a.payer(ctx, pr)
	return tope.ChargeTo(ctx, who)
}

// Allow gasta una petición del cupo de quien lleva el token, el mismo que gasta la API. Con ok falso, retry dice cuánto
// esperar y over, qué tope se pasó y quién puede subirlo.
func (a *API) Allow(ctx context.Context, pr tokens.Principal) (retry time.Duration, over string, ok bool) {
	payer, org := a.payer(ctx, pr)
	got := a.spend(pr, payer, org)
	if got.ok {
		return 0, "", true
	}
	return max(time.Until(got.reset), time.Second), got.over, false
}
