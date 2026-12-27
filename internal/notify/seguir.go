package notify

import (
	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// followVerbs dice, para el correo y el teléfono, qué pasó en algo que la persona sigue (avisos de internal/conv/seguidores.go).
var followVerbs = map[string]idioma.Texto{
	"follow_comment":  textos.EnjambreAccesoVerboComento,
	"follow_version":  textos.EnjambreAccesoVerboSubioVersion,
	"follow_merged":   textos.EnjambreAccesoVerboUnio,
	"follow_closed":   textos.EnjambreAccesoVerboCerro,
	"follow_approved": textos.EnjambreAccesoVerboVistoBueno,
	"follow_changes":  textos.EnjambreAccesoVerboPidioCambios,
}

// FollowVerb es el verbo de un aviso a quien sigue; false si kind no es de esos.
func FollowVerb(kind string) (idioma.Texto, bool) {
	v, ok := followVerbs[kind]
	return v, ok
}
