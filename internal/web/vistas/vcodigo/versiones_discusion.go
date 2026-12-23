package vcodigo

import (
	"jighub/internal/conv"
	"jighub/internal/web/vistas/vbase"
)

// RelSocial son las reacciones y la discusión en la ficha de una versión.
type RelSocial struct {
	Talk      vbase.ChangeVM // lo que pide reactionsBar
	Reactions conv.Comment
	Number    int // la discusión de la versión que quien mira puede ver; 0 si no
	Hidden    bool
	// CanAnnounce: quien mira puede abrir discusiones de versiones en este proyecto. CanOpen: además, esta todavía no tiene.
	CanAnnounce, CanOpen bool
}
