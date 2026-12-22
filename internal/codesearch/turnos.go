package codesearch

import "context"

// Indexar lee y trocea contenido de muchos archivos: en un servidor pequeño solo puede hacerlo un proyecto a la vez, o los que
// diga SetMaxIndexing, aunque lo pidan a la vez las páginas y la cola.
var turnos = make(chan struct{}, 1)

// SetMaxIndexing fija cuántos proyectos se indexan a la vez. Se llama al arrancar, antes de indexar nada.
func SetMaxIndexing(n int) { turnos = make(chan struct{}, max(n, 1)) }

// turno espera un puesto hasta que venza ctx y devuelve cómo soltarlo.
func turno(ctx context.Context) (func(), error) {
	actual := turnos
	select {
	case actual <- struct{}{}:
		return func() { <-actual }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
