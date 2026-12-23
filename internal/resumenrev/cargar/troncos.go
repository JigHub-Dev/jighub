package cargar

// La comparación entre dos troncos: el diff neto entre un punto de uno y un punto de otro. Cada lado se lee de su tronco.

import (
	"cmp"
	"context"
	"strconv"

	"jighub/internal/jigd"
	"jighub/internal/resumenrev"
)

// statRows es el máximo de filas que jig da en un `diff` con stat.
const statRows = 10_000

// CrossJD es lo que se pide a jig entre dos troncos; lo cumple *jigd.Client.
type CrossJD interface {
	JD
	StatHead(ctx context.Context, project string, tx any, path string, limit int) (jigd.Diff, error)
	DiffAll(ctx context.Context, project string, tx any) (jigd.Diff, error)
}

// Point es un @N de un tronco ("" o «principal» es principal).
type Point struct {
	Trunk string
	Tx    uint64
}

// Cross resume la diferencia neta entre dos puntos de troncos distintos; entre ellos no hay orden de @N. Los responsables son los
// del CODEOWNERS de from y las zonas, las de principal: solo se saben si to es de principal. Que no exista un punto es
// jigd.IsNotFound.
func Cross(ctx context.Context, jd CrossJD, project string, from, to Point) (resumenrev.ReviewDigest, error) {
	name := func(x Point) string { return cmp.Or(x.Trunk, jigd.Principal) }
	spec := name(from) + "@" + strconv.FormatUint(from.Tx, 10) + ".." + name(to) + "@" + strconv.FormatUint(to.Tx, 10)
	head := jigd.WithTrunk(ctx, "")
	d, err := jd.StatHead(head, project, spec, "", statRows)
	if err == nil && len(d.Files) < d.Matching { // hay más archivos que filas: entera, por páginas
		d, err = jd.DiffAll(head, project, spec)
	}
	if err != nil {
		return resumenrev.ReviewDigest{}, err
	}
	out, err := digest(head, jd, project, d, side{jigd.WithTrunk(ctx, from.Trunk), from.Tx}, side{jigd.WithTrunk(ctx, to.Trunk), to.Tx},
		name(to) == jigd.Principal)
	out.From, out.To, out.FromTrunk, out.ToTrunk = from.Tx, to.Tx, name(from), name(to)
	return out, err
}
