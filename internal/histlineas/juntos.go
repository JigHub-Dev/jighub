package histlineas

// FollowMoves pide de cada cambio la lista de sus archivos y después el diff del propio y de los que perdieron líneas, y jig
// rehace el cambio en cada llamada. `diff` sin `stat` ni ruta le cuesta lo mismo que la lista y trae además el texto: se pide eso
// en su lugar y los diffs salen de la respuesta. El texto de cada archivo es el mismo que pidiéndolo solo; el que no cabe en el
// tope de jig llega sin ninguno, y entonces (o si la respuesta pasa de maxJoined) se pide archivo a archivo.

import (
	"context"
	"slices"

	"jighub/internal/jigd"
)

// maxJoined es lo que se retiene en memoria de una respuesta, y solo la de un cambio a la vez.
const maxJoined = 1 << 20

// wholeSource es MoveSource más el diff de todos los archivos de un cambio en una respuesta (*jigd.Client).
type wholeSource interface {
	MoveSource
	DiffLight(ctx context.Context, project string, tx any, path string) (jigd.Diff, error)
}

// joined es de un solo cálculo: no se usa desde varias goroutines.
type joined struct {
	wholeSource
	tx    uint64
	files []jigd.FileDiff // los de tx, con su texto; nil: no hay ninguno retenido
}

func (j *joined) DiffStat(ctx context.Context, project string, tx uint64) (jigd.Diff, error) {
	j.files = nil
	d, err := j.DiffLight(ctx, project, tx, "")
	if err != nil {
		return d, err
	}
	if d.Hidden == 0 && weight(d.Files) <= maxJoined {
		j.tx, j.files = tx, slices.Clone(d.Files)
	}
	for i := range d.Files { // la lista sale sin texto: quien se la queda no retiene los diffs
		d.Files[i].Diff = ""
	}
	return d, nil
}

func (j *joined) DiffPath(ctx context.Context, project string, tx any, path string) (jigd.Diff, error) {
	if n, ok := tx.(uint64); !ok || n != j.tx || j.files == nil {
		return j.wholeSource.DiffPath(ctx, project, tx, path)
	}
	if f, found := fileOf(jigd.Diff{Files: j.files}, path); found {
		return jigd.Diff{Files: []jigd.FileDiff{f}}, nil
	}
	return jigd.Diff{}, nil
}

// weight es, por lo alto, lo que ocupan en memoria.
func weight(files []jigd.FileDiff) (n int) {
	for _, f := range files {
		n += 256 + len(f.Path) + len(f.OldPath) + len(f.Diff)
	}
	return n
}
