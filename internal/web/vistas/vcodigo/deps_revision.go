package vcodigo

import (
	"jighub/internal/deps"
	"jighub/internal/deps/lockfile"
	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/web/vistas/vbase"
	"slices"
	"strconv"
	"strings"
)

// DepsRevVM es el dato de la página y del panel.
type DepsRevVM struct {
	vbase.Page
	Panel          bool
	What, BackHref string
	URL            string // la página entera
	Version        int    // de la propuesta
	Faults         bool
	Err            string
	Review         deps.Review
}

// depsTouched dice si un cambio toca algún archivo de bloqueo.
func depsTouched(paths ...string) bool { return slices.ContainsFunc(paths, lockfile.Recognizes) }

func DepsChangeTouches(files []jigd.Change) bool {
	return slices.ContainsFunc(files, func(f jigd.Change) bool { return lockfile.Recognizes(f.Path) })
}

func DepsProposalTouches(changes []proposals.Change) bool {
	return slices.ContainsFunc(changes, func(c proposals.Change) bool { return depsTouched(c.Path, c.OldPath) })
}

func DepsReviewURL(base, key string, n uint64) string {
	return base + "/dependencias/revision?" + key + "=" + strconv.FormatUint(n, 10)
}

// depsBumpLabel es lo que le pasa a un paquete, con su etiqueta.
func depsBumpLabel(b deps.Bump) (kind, label, versions string) {
	switch {
	case len(b.From) == 0:
		return "info", "nuevo", strings.Join(b.To, ", ")
	case len(b.To) == 0:
		return "neutro", "quitado", strings.Join(b.From, ", ")
	}
	return "neutro", "cambia", strings.Join(b.From, ", ") + " → " + strings.Join(b.To, ", ")
}
