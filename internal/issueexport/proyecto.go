package issueexport

import (
	"context"
	"io"

	"github.com/google/uuid"

	"jighub/internal/issuefile"
	"jighub/internal/store"
)

// Write escribe en out el archivo de los issues de p tal como lo ve u, para meterlo dentro de otro (la exportación del proyecto
// entero, internal/projectexport). No mira permisos ni guarda fila: los pone quien llama. refs son los otros proyectos que el
// archivo puede nombrar, y que quien lo descargue tiene que seguir leyendo. imagesLeft son las imágenes de los textos que no van.
func (s *Service) Write(ctx context.Context, out io.Writer, p store.Project, u store.User) (counts issuefile.Counts, refs []uuid.UUID, imagesLeft int, err error) {
	res, err := s.build(ctx, out, p, u, false)
	return res.counts, res.refs, res.left, err
}
