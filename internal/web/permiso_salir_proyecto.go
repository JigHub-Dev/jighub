package web

import (
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/textos"
)

func init() {
	machinePermLabel[string(authz.ProjectLeave)] = textos.ProyectoVariosPermSalirProyectos.En(idioma.ES)
}
