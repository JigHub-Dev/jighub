package vbase

import (
	"context"

	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/textos"
)

var ClosedPhrase = textos.ProyectoVariosProyectosPronto.En(idioma.ES)

// codeClosed dice si para quien hace esta petición está cerrado. ctx es el de la petición (lleva al actor, ver withActor).
func CodeClosed(ctx context.Context) bool {
	if !authz.CodeRestricted() {
		return false
	}
	who, ok := authz.ActorFrom(ctx)
	return !ok || !authz.MayReachJigd(ctx, who)
}
