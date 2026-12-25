package tokens

import (
	"context"
	"sync"
)

// Lo que solo depende de quien pide (su horario, sus troncos) se lee una vez en todo un canje, no una por proyecto.

type porPeticionKey struct{}

// porPeticion abre la memoria de una petición; si ctx ya la tiene, sigue con ella.
func porPeticion(ctx context.Context) context.Context {
	if _, ok := ctx.Value(porPeticionKey{}).(*sync.Map); ok {
		return ctx
	}
	return context.WithValue(ctx, porPeticionKey{}, &sync.Map{})
}

// unaVez lee con read y recuerda el resultado bajo key mientras dure la petición; sin memoria abierta lee cada vez. Un error no
// se recuerda.
func unaVez[T any](ctx context.Context, key any, read func() (T, error)) (T, error) {
	memo, _ := ctx.Value(porPeticionKey{}).(*sync.Map)
	if memo != nil {
		if v, ok := memo.Load(key); ok {
			return v.(T), nil
		}
	}
	v, err := read()
	if err == nil && memo != nil {
		memo.Store(key, v)
	}
	return v, err
}
