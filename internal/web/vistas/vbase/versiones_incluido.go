package vbase

import (
	"jighub/internal/deployments"
)

// ReleaseRef es una versión nombrada desde la página de un cambio.
type ReleaseRef struct {
	Tag, Href  string
	Prerelease bool
}

// ChangeReleases dice dónde salió un cambio.
type ChangeReleases struct {
	First    *ReleaseRef // la primera que lo incluye
	Stable   *ReleaseRef // la primera que no es preliminar; puede ser la misma
	Reverted bool        // hoy está revertido: si no salió, ya no saldrá
}

// Salida es lo que se sabe de dónde está ya un cambio fuera de su página: en un issue cerrado y en una propuesta unida.
type Salida struct {
	Releases *ChangeReleases
	Envs     []deployments.Presence // solo para miembros: los entornos no se publican
}
