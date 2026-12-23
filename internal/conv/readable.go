package conv

import (
	"context"

	"github.com/google/uuid"
)

// Lectura entre proyectos. Una referencia o un enlace a otro proyecto de la organización (`otro#12`, `org/otro@3`) solo se
// enlaza, y solo enseña su título, a quien puede leer ese otro proyecto. Este paquete no decide permisos (eso es de Can() en
// la capa web y de la API): quien atiende la petición pone en el contexto, con WithReadable, la función que dice qué proyectos
// lee quien mira. Sin ella no se lee ningún otro proyecto: lo seguro es no enlazar. El propio proyecto siempre se lee.

// ReadFunc dice si quien mira puede leer el proyecto.
type ReadFunc func(ctx context.Context, projectID uuid.UUID) bool

type readableKey struct{}

// WithReadable devuelve un contexto que sabe qué proyectos puede leer quien mira.
func WithReadable(ctx context.Context, f ReadFunc) context.Context {
	return context.WithValue(ctx, readableKey{}, f)
}

// CanRead dice si quien mira puede leer `target` estando en el proyecto `own`.
func CanRead(ctx context.Context, own, target uuid.UUID) bool {
	if target == own {
		return true
	}
	f, _ := ctx.Value(readableKey{}).(ReadFunc)
	return f != nil && f(ctx, target)
}

type memberKey struct{}

// WithMember devuelve un contexto que sabe de qué proyectos es miembro quien mira: lo que solo ven los miembros (la cola de
// agentes) no se puede filtrar en los demás.
func WithMember(ctx context.Context, f ReadFunc) context.Context {
	return context.WithValue(ctx, memberKey{}, f)
}

// IsMember dice si quien mira es miembro del proyecto. Sin función en el contexto, no lo es de ninguno.
func IsMember(ctx context.Context, project uuid.UUID) bool {
	f, _ := ctx.Value(memberKey{}).(ReadFunc)
	return f != nil && f(ctx, project)
}
