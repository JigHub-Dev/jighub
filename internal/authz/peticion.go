package authz

import (
	"context"
	"sync"
)

type actorKey struct{}

// WithActor deja en el contexto quién hace la petición (o por quién actúa una tarea de fondo), con los límites de su token si vino
// con uno. who se llama solo si alguien pregunta (el emisor de tokens hacia jigd, al escribir) y una sola vez.
func WithActor(ctx context.Context, who func() Actor) context.Context {
	return context.WithValue(ctx, actorKey{}, sync.OnceValue(who))
}

// ActorFrom devuelve ese actor. false dice que el contexto no viene de nadie; una petición sin sesión devuelve el anónimo y true.
func ActorFrom(ctx context.Context) (Actor, bool) {
	who, ok := ctx.Value(actorKey{}).(func() Actor)
	if !ok {
		return Actor{}, false
	}
	return who(), true
}
