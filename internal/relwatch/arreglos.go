package relwatch

import (
	"context"
	"strconv"

	"github.com/google/uuid"

	"jighub/internal/notify"
	"jighub/internal/store"
)

// FixReleased le dice a user que el arreglo del issue number ya salió en la versión tag. Si no puede leer el proyecto, o no
// quiere esos avisos, no se le dice nada. El texto lleva el número y la etiqueta, nunca el título.
func (s *Service) FixReleased(ctx context.Context, p store.Project, user uuid.UUID, number int, tag string, prerelease bool) error {
	n := strconv.Itoa(number)
	version := "la versión "
	if prerelease {
		version = "la versión preliminar "
	}
	_, err := s.notify(ctx, p, []uuid.UUID{user}, notify.KindRelease, "version "+tag+" issue "+n,
		"El arreglo de #"+n+" salió en "+version+tag+" de ", "", "", "/issues/"+n)
	return err
}
