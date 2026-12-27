package vadmin

import (
	"context"

	"jighub/internal/community"
	"jighub/internal/textos"
)

// outsideAuthor nombra a quien abrió algo de la cola.
func outsideAuthor(ctx context.Context, x community.OutsideItem) string {
	if x.Agent {
		return textos.OrgFAuthorAgent.T(ctx, x.Author)
	}
	return "@" + x.Author
}
