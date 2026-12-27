package vbase

import (
	"context"

	"jighub/internal/estado"
	"jighub/internal/idioma"
	"jighub/internal/textos"
)

const (
	StatusPath      = "/estado-del-servicio"
	StatusAdminPath = "/admin/estado"
)

// ServiceStatusVM es la página pública.
type ServiceStatusVM struct {
	Page
	Snap estado.Snapshot
	Mail bool // se ofrece el aviso por correo (estado_seguir.go)
}

// ServiceStatusAdminVM es la pantalla de administración.
type ServiceStatusAdminVM struct {
	Page
	Public     bool
	Parts      []estado.Part
	Open, Past []estado.Incident
	Followers  int // direcciones apuntadas al aviso por correo; la lista no se enseña
}

// statusHeadline resume la foto: su color y la frase.
func statusHeadline(ctx context.Context, st estado.Snapshot) (kind, text string) {
	switch n := len(st.Open); {
	case n == 1:
		return "aviso", textos.ComunidadPortalEstadoUnAbierto.T(ctx)
	case n > 1:
		return "aviso", textos.ComunidadPortalEstadoVariosAbiertos.T(ctx, idioma.Numero(ctx, n))
	}
	for _, p := range st.Parts {
		if !p.OK {
			return "peligro", textos.ComunidadPortalEstadoNoResponde.T(ctx)
		}
	}
	return "ok", textos.ComunidadPortalEstadoTodo.T(ctx)
}

// statusPart es cómo está una parte: no responde, responde con un incidente abierto o funciona.
func statusPart(ctx context.Context, p estado.Part, open []estado.Incident) (kind, text string) {
	if !p.OK {
		return "peligro", textos.ComunidadPortalEstadoParteNoResponde.T(ctx)
	}
	for _, in := range open {
		if in.Part == p.Key {
			return "aviso", textos.ComunidadPortalEstadoParteConIncidente.T(ctx)
		}
	}
	return "ok", textos.ComunidadPortalEstadoParteFunciona.T(ctx)
}

// statusPartName es estado.PartName en el idioma de ctx.
func statusPartName(ctx context.Context, key string) string {
	switch key {
	case estado.PartCode:
		return textos.ComunidadPortalEstadoMotor.T(ctx)
	case estado.PartJobs:
		return textos.ComunidadPortalEstadoTrabajos.T(ctx)
	}
	return estado.PartName(key)
}
