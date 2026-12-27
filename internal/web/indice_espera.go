package web

import (
	"context"
	"errors"
	"sync"
	"time"

	"jighub/internal/obs"
)

// pagePatience es lo más que las páginas esperan, entre todas sus llamadas, a una puesta al día del índice.
const pagePatience = 2 * time.Second

// errIndexBehind dice que la puesta al día sigue en marcha y la página se pinta con lo que hay.
var errIndexBehind = errors.New("el índice sigue poniéndose al día") // idioma: no

// catchUps son las puestas al día que alguna página está esperando, una por clave. El trabajo va aparte de la petición: quien
// deja de esperar no lo corta. La paciencia se cuenta desde que empezó, así que una página que la pide cinco veces (o la
// siguiente visita) no vuelve a esperar entera cada vez. El valor cero vale.
type catchUps struct {
	mu sync.Mutex
	m  map[string]*catchUp
}

type catchUp struct {
	done  chan struct{}
	until time.Time // desde aquí nadie la espera
	err   error     // se lee con done cerrado
}

// wait corre work (con limit de plazo), o se une a la que ya corre con esa clave, y la espera hasta patience desde que
// empezó. Devuelve lo que dio work, o errIndexBehind si sigue corriendo.
func (g *catchUps) wait(ctx context.Context, key string, patience, limit time.Duration, work func(context.Context) error) error {
	g.mu.Lock()
	c := g.m[key]
	if c == nil {
		c = &catchUp{done: make(chan struct{}), until: time.Now().Add(patience)}
		if g.m == nil {
			g.m = map[string]*catchUp{}
		}
		g.m[key] = c
		go func() {
			defer func() {
				g.mu.Lock()
				delete(g.m, key)
				g.mu.Unlock()
				close(c.done)
			}()
			defer obs.Rescue("web.indice", &c.err)
			wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), limit)
			defer cancel()
			c.err = work(wctx)
		}()
	}
	g.mu.Unlock()
	select {
	case <-c.done:
		return c.err
	default:
	}
	timer := time.NewTimer(time.Until(c.until))
	defer timer.Stop()
	select {
	case <-c.done:
		return c.err
	case <-timer.C:
		return errIndexBehind
	case <-ctx.Done():
		return ctx.Err()
	}
}
