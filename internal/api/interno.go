package api

import (
	"context"
	"sync"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/tokens"
	"jighub/internal/tope"
)

// El servidor MCP (internal/mcpsrv) usa jighub a través de estas mismas rutas: así sus herramientas tienen los permisos,
// el archivado, el alcance de los agentes, el cupo por organización y la auditoría de la API sin repetirlos. Autentica y
// cuenta la petición MCP una sola vez y sus llamadas internas no vuelven a gastar el cupo del token; el de cada organización
// (limite_org.go) lo gasta la primera que la toca (OncePerOrg).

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

type orgPaidKey struct{}

// orgPaid son las organizaciones cuyo cupo ya pagó un mensaje de /mcp.
type orgPaid struct {
	mu   sync.Mutex
	done map[uuid.UUID]bool
}

// OncePerOrg da la marca de un mensaje de /mcp: las llamadas internas cuyo contexto la lleve gastan, entre todas, una petición
// del cupo de cada organización que toquen. Así una herramienta que lee varias veces no agota el cupo ni se queda a medias por
// él. Fuera de una llamada interna (Internal) no hace nada, y ninguna petición de fuera puede ponerla.
func OncePerOrg() func(context.Context) context.Context {
	paid := &orgPaid{done: map[uuid.UUID]bool{}}
	return func(ctx context.Context) context.Context { return context.WithValue(ctx, orgPaidKey{}, paid) }
}

// eachPays quita la marca: cada lectura o proyecto de un lote gasta lo suyo, como por HTTP.
func eachPays(ctx context.Context) context.Context {
	return context.WithValue(ctx, orgPaidKey{}, (*orgPaid)(nil))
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
	got := rate{ok: true}
	// El tope propio de /mcp, si la administración lo puso, se mira antes: lo que niega no gasta del cupo del token.
	if limit := a.mcpLimit(); limit > 0 {
		got = a.count("mcp:"+payer.String(), limit, "Pasaste el límite de %d peticiones por minuto a /mcp, contando las de tus agentes. "+
			"Ese tope lo puede subir la administración de esta instalación.")
	}
	if got.ok {
		got = a.spend(pr, payer, org)
	}
	if got.ok {
		return 0, "", true
	}
	return max(time.Until(got.reset), time.Second), got.over, false
}
