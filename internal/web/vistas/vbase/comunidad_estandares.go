package vbase

import (
	"jighub/internal/community"
)

// communitySet es el resultado de decidir la fuente de los archivos de comunidad de un proyecto para quien mira.
type CommunitySet struct {
	Files   []community.ResolvedFile
	Root    map[string]string // la raíz del propio proyecto
	Profile *ProjectRef       // el proyecto `perfil` de la organización, si existe y quien mira lo puede ver; nil si no
	// ProfileRoot es la raíz de ese proyecto.
	ProfileRoot map[string]string
	// Unread: no se pudo leer alguna raíz, así que lo que no aparece puede estar.
	Unread bool
}
