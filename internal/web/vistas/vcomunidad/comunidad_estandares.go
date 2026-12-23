package vcomunidad

import (
	"jighub/internal/community"
)

// StandardVM es un ítem de «Estándares de comunidad» ya listo para pintar.
type StandardVM struct {
	Label     string
	Help      string
	Done      bool
	Detail    string // lo encontrado: una ruta, la licencia…
	SeeHref   string // dónde verlo, si está hecho
	Inherited bool
	From      string // org/perfil, si es heredado
	FromHref  string
	FixLabel  string // cómo añadirlo, si falta
	FixHref   string
	// CreateHref abre el editor de la web con la ruta ya puesta; solo para quien mantiene y puede editar.
	CreateHref string
}

// missingProfileNote completa el aviso de un archivo que falta: si la organización tiene un proyecto `perfil`, tampoco tiene el archivo.
func missingProfileNote(vm CommunityFileVM) string {
	if !community.Inheritable(vm.File.Key) {
		return ""
	}
	if vm.HasProfile {
		return " Tampoco lo tiene " + vm.ProfileName + ", el proyecto perfil de la organización, que lo daría a todos sus proyectos."
	}
	return " Si lo añades al proyecto perfil de la organización, lo heredan todos sus proyectos que no tengan el suyo."
}
