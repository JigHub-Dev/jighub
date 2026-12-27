package vcomunidad

import (
	"context"
	"jighub/internal/conv"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"time"
)

// FirstPostsVM es la página «En espera».
type FirstPostsVM struct {
	vbase.Page
	Base      string
	Moderator bool
	Waiting   []HeldRow
	Done      []HeldRow
}

// HeldRow es un texto de la cola.
type HeldRow struct {
	ID, Author, Where, Subject, Title, Body, State, Note, DecidedBy string
	At                                                              time.Time
	// Changes son los archivos de una propuesta en espera.
	Changes []conv.HeldChange
}

// heldChangeLabel dice de un vistazo qué hace la propuesta con un archivo.
func heldChangeLabel(ctx context.Context, c conv.HeldChange) string {
	switch c.Op {
	case "add":
		return textos.ComunidadPortalEsperaNuevo.T(ctx, c.Path)
	case "delete":
		return textos.ComunidadPortalEsperaBorra.T(ctx, c.Path)
	case "rename":
		return textos.ComunidadPortalEsperaRenombra.T(ctx, c.OldPath, c.Path)
	}
	return textos.ComunidadPortalEsperaCambia.T(ctx, c.Path)
}

// heldOffLabel y heldOnLabel son los botones del proyecto: con la organización puesta, lo suyo solo cuenta si ella la quita.
func heldOffLabel(ctx context.Context, org bool) string {
	if org {
		return textos.ComunidadPortalEsperaQuitarProyecto.T(ctx)
	}
	return textos.ComunidadPortalEsperaDejarRetener.T(ctx)
}

func heldOnLabel(ctx context.Context, org bool) string {
	if org {
		return textos.ComunidadPortalEsperaAunque.T(ctx)
	}
	return textos.ComunidadPortalEsperaRetener.T(ctx)
}
