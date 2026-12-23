package vcuentas

import (
	"github.com/google/uuid"
	"jighub/internal/accounts"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
	"strings"
)

// ClosingVM es la pantalla de borrado.
type ClosingVM struct {
	vbase.Page
	Plan   accounts.ClosingPlan
	JigIDs map[uuid.UUID]string // por proyecto del plan: el id de jig que se enseña, viaja con la confirmación
}

// mentions y slugs ponen los nombres de una lista en una frase.
func mentions(handles []string) string {
	out := make([]string, len(handles))
	for i, h := range handles {
		out[i] = "@" + h
	}
	return strings.Join(out, ", ")
}

func slugs(orgs []store.Organization) []string {
	out := make([]string, len(orgs))
	for i, o := range orgs {
		out[i] = o.Slug
	}
	return out
}
