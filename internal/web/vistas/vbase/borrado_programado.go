package vbase

import (
	"context"
	"time"
)

type CtxDeletion struct{}

// deletionBanner es el aviso de la cabecera de un proyecto archivado; «se borra» solo si hay un borrado programado.
func deletionBanner(ctx context.Context) string {
	if at, ok := ctx.Value(CtxDeletion{}).(time.Time); ok {
		return "Este proyecto está archivado y se borrará el " + FechaHora(at) + "."
	}
	return "Este proyecto está archivado: es de solo lectura."
}
