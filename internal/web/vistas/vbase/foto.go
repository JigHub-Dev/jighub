package vbase

import (
	"context"
)

const PhotoUploadOff = "Subir foto está desactivado en esta instalación." // idioma: no (lo usa org_imagen; aquí se pinta FotoApagada)

type PhotoUploadKey struct{}

// photoUploadOn dice a las plantillas si se puede subir foto (JIGHUB_FOTO_SUBIDA).
func photoUploadOn(ctx context.Context) bool {
	on, _ := ctx.Value(PhotoUploadKey{}).(bool)
	return on
}
