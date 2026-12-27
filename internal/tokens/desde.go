package tokens

// Cuando una sesión de máquina reemplaza a otra de la misma cuenta, el corte de la anterior lleva una hora y la nueva se firma
// desde ella. `iat` y el corte van en segundos enteros: la hora es el primer segundo que todavía no empezó.

import (
	"context"
	"time"
)

type sinceKey struct{}

// NextSecond da el comienzo del próximo segundo y un contexto con el que lo firmado a una máquina lleva `iat` de él en
// adelante. Antes de entregarlo hay que esperar con Reach.
func (e *Exchanger) NextSecond(ctx context.Context) (context.Context, time.Time) {
	from := e.now().Truncate(time.Second).Add(time.Second)
	return context.WithValue(ctx, sinceKey{}, from), from
}

// Reach espera a que llegue esa hora (menos de un segundo): así no se entrega nada con `iat` en el futuro.
func (e *Exchanger) Reach(ctx context.Context, from time.Time) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(from.Sub(e.now())):
		return nil
	}
}
