package accounts

import (
	"github.com/google/uuid"

	"jighub/internal/authz"
)

// orgDefaultsAct es lo que hay que poder para cambiar lo que org pone a sus proyectos: con una sesión de la web, org.settings;
// con un token (también el de un agente), org.defaults marcado y sin recortar a proyectos.
func orgDefaultsAct(c Caller, org uuid.UUID) (authz.Action, error) {
	switch {
	case c.Actor.Token != nil:
		if c.Actor.Token.ProjectBounded(org) {
			return "", forbidden("Un token recortado a proyectos no cambia los ajustes de la organización.") // idioma: no, solo lo ve un token
		}
		return authz.OrgDefaults, nil
	case !c.Actor.IsHuman():
		return "", forbidden("Un agente cambia esto con un token que lleve org.defaults.") // idioma: no, solo lo ve un token
	}
	return authz.OrgSettings, nil
}
