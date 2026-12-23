package vbase

import (
	"jighub/internal/releases"
)

// HomeExtra es lo que la portada de un proyecto añade: la última versión y, a sus miembros, los entornos.
type HomeExtra struct {
	Envs   []HomeEnv
	Latest *releases.Release
	Files  []releases.Asset // los archivos listos de la última versión
	Base   string
}
