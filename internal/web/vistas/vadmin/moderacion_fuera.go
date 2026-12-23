package vadmin

import (
	"jighub/internal/community"
)

// outsideAuthor nombra a quien abrió algo de la cola.
func outsideAuthor(x community.OutsideItem) string {
	if x.Agent {
		return "@" + x.Author + " (agente)"
	}
	return "@" + x.Author
}
