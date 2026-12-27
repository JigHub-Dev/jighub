package vbase

import (
	"context"
	"time"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

type CtxDeletion struct{}

// deletionBanner es el aviso de la cabecera de un proyecto archivado; «se borra» solo si hay un borrado programado.
func deletionBanner(ctx context.Context) string {
	if at, ok := ctx.Value(CtxDeletion{}).(time.Time); ok {
		return textos.EnjambreAgentesBorradoCabecera.T(ctx, idioma.DiaHora(ctx, at.Local()))
	}
	return textos.EnjambreAgentesArchivado.T(ctx)
}
