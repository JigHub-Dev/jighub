package tope

// Quien se identifica bien deja de contar contra su dirección: un equipo o un enjambre que sale por una sola IP no comparte
// el cupo. La puerta que limita por dirección se apunta a escuchar y quien verifica la credencial avisa. Esto solo elige
// qué cupo se cobra: no autoriza nada.

import (
	"context"
	"sync"
)

// Con qué se identificó la petición. ByBody es la que trae la credencial en el cuerpo (los canjes de /oauth/token).
const (
	ByBody   = ""
	ByHeader = "cabecera"
	ByCookie = "cookie"
)

type watcherKey struct{}

type watcher struct {
	up            *watcher
	proven        func(by, account string)
	refused       func(by string)
	once, refusal sync.Once
}

// WatchIdentity deja en el contexto a quién avisar cuando una credencial se verifica (proven) o no vale (refused). Cada
// escucha recibe como mucho un aviso de cada clase por petición. refused puede ser nil.
func WatchIdentity(ctx context.Context, proven func(by, account string), refused func(by string)) context.Context {
	up, _ := ctx.Value(watcherKey{}).(*watcher)
	return context.WithValue(ctx, watcherKey{}, &watcher{up: up, proven: proven, refused: refused})
}

// Proven avisa de que la credencial de la petición se verificó y es de account.
func Proven(ctx context.Context, by, account string) {
	for w, _ := ctx.Value(watcherKey{}).(*watcher); w != nil; w = w.up {
		w.once.Do(func() { w.proven(by, account) })
	}
}

// Refused avisa de que la credencial de la petición no vale.
func Refused(ctx context.Context, by string) {
	for w, _ := ctx.Value(watcherKey{}).(*watcher); w != nil; w = w.up {
		if w.refused != nil {
			w.refusal.Do(func() { w.refused(by) })
		}
	}
}
