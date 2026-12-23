package codesearch

import "context"

// Turn es el hueco y la cuota de una búsqueda para quien busca en el código desde fuera de este paquete (internal/usos): toma
// un hueco (o usa el de Enter) y, al llamar a done, apunta a quien pide el tiempo que trabajó con él.
func Turn(ctx context.Context) (done func(), err error) { return turn(ctx) }
