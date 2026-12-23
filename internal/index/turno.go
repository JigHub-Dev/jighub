package index

// Una sola puesta al día a la vez por proyecto y por índice. La web, la API (cada petición de símbolos, de cambios de una carpeta
// o de archivos), el vigía y la cola pueden pedir lo mismo a la vez; sin turno cada uno repetía las mismas llamadas a jig y las
// mismas escrituras.

import (
	"context"
	"sync"

	"github.com/google/uuid"
)

const (
	turnLog   = "log"   // trunk_index (Refresh)
	turnPaths = "rutas" // path_touch (RefreshPaths)
)

type turnKey struct {
	kind    string
	project uuid.UUID
}

// turns guarda un canal de un puesto por índice y proyecto.
var turns sync.Map

func turnOf(kind string, project uuid.UUID) chan struct{} {
	ch, _ := turns.LoadOrStore(turnKey{kind, project}, make(chan struct{}, 1))
	return ch.(chan struct{})
}

// tryTurn toma el turno solo si está libre.
func tryTurn(t chan struct{}) bool {
	select {
	case t <- struct{}{}:
		return true
	default:
		return false
	}
}

// waitTurn espera el turno mientras dure ctx.
func waitTurn(ctx context.Context, t chan struct{}) error {
	select {
	case t <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
