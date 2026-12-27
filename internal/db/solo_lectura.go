package db

import (
	"context"
	"strings"
	"sync/atomic"
)

type soloLecturaKey struct{}

type anuladaKey struct{}

// apuntado es lo que se anota de un contexto de SoloLectura.
type apuntado struct{ quiso, despues atomic.Bool }

// SoloLectura devuelve un contexto con el que nada se escribe en la base: la sentencia no sale hacia ella y queda anotado,
// que es lo que dice la función. La conexión sigue sirviendo. Lo usa la precarga de páginas, que no puede marcar nada como
// visto. Vale para las consultas del pool con trazador (Connect).
func SoloLectura(ctx context.Context) (context.Context, func() bool) {
	l := &apuntado{}
	return context.WithValue(ctx, soloLecturaKey{}, l), l.quiso.Load
}

// Mantenimiento devuelve ctx sin la solo lectura, para lo que pone al día datos de todos (caducar un plazo vencido) antes de
// leerlos: no es de quien mira, da igual que lo dispare una precarga, y sin ello la página no se podría adelantar.
func Mantenimiento(ctx context.Context) context.Context {
	if !EsSoloLectura(ctx) {
		return ctx
	}
	return context.WithValue(ctx, soloLecturaKey{}, nil)
}

// Despues dice si una marca de «visto» no se escribe ahora porque la página aún no se ha visto, y lo anota: quien la iba a
// escribir se la salta y pinta como si ya la hubiera puesto. Quien use la página vuelve a pedirla y entonces se escribe.
func Despues(ctx context.Context) bool {
	l, ok := ctx.Value(soloLecturaKey{}).(*apuntado)
	if ok {
		l.despues.Store(true)
	}
	return ok
}

// QuedoAlgo dice si con ctx se dejó alguna marca para después.
func QuedoAlgo(ctx context.Context) bool {
	l, ok := ctx.Value(soloLecturaKey{}).(*apuntado)
	return ok && l.despues.Load()
}

// EsSoloLectura dice si ctx es de SoloLectura: para saltarse una escritura que no cambiaría nada.
func EsSoloLectura(ctx context.Context) bool {
	_, ok := ctx.Value(soloLecturaKey{}).(*apuntado)
	return ok
}

// frena dice si sql no debe salir con ctx, y en ese caso lo anota.
func frena(ctx context.Context, sql string) bool {
	l, ok := ctx.Value(soloLecturaKey{}).(*apuntado)
	if !ok || deTransaccion(sql) || !cambia(sql) {
		return false
	}
	l.quiso.Store(true)
	return true
}

// deTransaccion: abrir y cerrar una transacción no escribe nada.
func deTransaccion(sql string) bool {
	primera, _, _ := strings.Cut(strings.TrimSpace(sql), " ")
	switch strings.ToLower(strings.TrimSuffix(primera, ";")) {
	case "begin", "commit", "rollback", "savepoint", "release":
		return true
	}
	return false
}

// anulada es un contexto ya cancelado: pgx no llega a mandar la sentencia y devuelve su error.
func anulada(ctx context.Context) context.Context {
	ctx, cancela := context.WithCancel(context.WithValue(ctx, anuladaKey{}, true))
	cancela()
	return ctx
}
