package api

import (
	"context"
	"strings"

	"jighub/internal/antesdesubir"
	"jighub/internal/jigd"
	"jighub/internal/mensaje"
	"jighub/internal/releases"
	"jighub/internal/store"
)

// beforeUpgrade es antesdesubir.Look con el jig de la API, en el tronco trunk ("": principal).
func (a *API) beforeUpgrade(ctx context.Context, p store.Project, trunk string, from, to uint64, tasks []releases.TaskGroup) antesdesubir.Notes {
	var jig antesdesubir.Jig
	if a.t.JD != nil { // un *jigd.Client nil dentro de la interfaz no es nil
		jig = a.t.JD
	}
	if trunk != "" {
		ctx = jigd.WithTrunk(ctx, trunk)
	}
	return antesdesubir.Look(ctx, jig, p.JigdProject, from, to, tasks)
}

// releaseUpgrade es lo que mirar al pasar de from a to. Entre versiones de troncos distintos no hay un tramo que comparar y se
// dice que puede faltar. Los motivos son los de shown, donde ya se quitó lo que ocultó la moderación.
func (a *API) releaseUpgrade(ctx context.Context, p store.Project, to releases.Release, from *releases.Release,
	tasks []releases.TaskGroup, shown []releaseBringsChangeJSON) (out antesdesubir.Notes) {
	var fromTx uint64
	trunk, same := releases.TrunkName(to.Trunk), true
	if from != nil {
		fromTx, same = from.Tx, releases.TrunkName(from.Trunk) == trunk
	}
	if !same {
		fromTx = 0
	}
	if trunk == releases.TrunkName("") {
		trunk = ""
	}
	out = a.beforeUpgrade(ctx, p, trunk, fromTx, to.Tx, tasks)
	out.Partial = out.Partial || !same
	defer func() { out.Text = strings.TrimSpace(out.Markdown(false)) }()
	for i := range out.Breaking {
		c := &out.Breaking[i]
		c.Motive = ""
		for _, x := range shown {
			if x.Tx == c.Tx && x.Trunk == c.Trunk {
				c.Motive = mensaje.Titulo(x.Motive)
				break
			}
		}
	}
	return out
}
