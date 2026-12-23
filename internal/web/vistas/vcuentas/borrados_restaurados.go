package vcuentas

import (
	"jighub/internal/purgados"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vadmin"
	"jighub/internal/web/vistas/vbase"
	"strings"
)

// restoredProject es un proyecto borrado del todo del que hoy queda algo.
type RestoredProject struct {
	Gone    purgados.GoneProject
	Row     *store.ListRestoreClosedProjectsRow // nil: en la base no está
	JigName string                              // «»: jig no tiene nada con ese identificador
}

// Name es cómo se le enseña a quien administra.
func (p RestoredProject) Name() string {
	switch {
	case p.Row != nil:
		return p.Row.OrgSlug + "/" + p.Row.Slug
	case p.JigName != "":
		return p.JigName
	}
	return p.Gone.Project.String()
}

// Where dice qué volvió.
func (p RestoredProject) Where() string {
	var out []string
	if p.Row != nil {
		out = append(out, "en jighub")
	}
	if p.JigName != "" {
		out = append(out, "en jig como «"+p.JigName+"»")
	}
	return strings.Join(out, " y ")
}

// AdminRestoredVM es la lista y, con Confirm, la confirmación de borrar los marcados.
type AdminRestoredVM struct {
	vbase.Page
	Rows       []RestoredProject
	Confirm    bool
	JigDown    bool
	Quarantine []vadmin.QuarantineRow // lo demás que ha vuelto y está apartado (cuarentena.go)
}
