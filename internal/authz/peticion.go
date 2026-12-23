package authz

import (
	"context"
	"sync"

	"github.com/google/uuid"

	"jighub/internal/store"
)

type actorKey struct{}

// WithActor deja en el contexto quién hace la petición (o por quién actúa una tarea de fondo), con los límites de su token si vino
// con uno. who se llama solo si alguien pregunta (el emisor de tokens hacia jigd, al escribir) y una sola vez.
func WithActor(ctx context.Context, who func() Actor) context.Context {
	return context.WithValue(ctx, actorKey{}, sync.OnceValue(who))
}

// ActorIn es la cuenta u tal como actúa en ctx: con su token, si la petición vino con uno. Es lo que se anota en la auditoría
// cuando un servicio que solo recibe la cuenta lo llama la API.
func ActorIn(ctx context.Context, u store.User) Actor {
	if who, ok := ActorFrom(ctx); ok && who.ID == u.ID && who.Token != nil {
		return who
	}
	return ActorOf(u)
}

// UnmarkedAdmin dice si quien pide es account, administra la instalación y su credencial no lo lleva: lo que exime a la
// administración leyendo la cuenta (cupos) no le vale en esta petición.
func UnmarkedAdmin(ctx context.Context, account uuid.UUID) bool {
	who, ok := ActorFrom(ctx)
	return ok && who.ID == account && who.Unmarked
}

// ActorFrom devuelve ese actor. false dice que el contexto no viene de nadie; una petición sin sesión devuelve el anónimo y true.
func ActorFrom(ctx context.Context) (Actor, bool) {
	who, ok := ctx.Value(actorKey{}).(func() Actor)
	if !ok {
		return Actor{}, false
	}
	return who(), true
}
