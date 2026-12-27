package web

import (
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/textos"
)

func init() {
	machinePermLabel[string(authz.ProjectSections)] = textos.ProyectoVariosPermSeccionesProyecto.En(idioma.ES)
}
