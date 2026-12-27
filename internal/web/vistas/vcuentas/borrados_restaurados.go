package vcuentas

import (
	"context"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/purgados"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vadmin"
	"jighub/internal/web/vistas/vbase"
	"strings"
	"time"
)

// DatosRoleText es authz.Role.Label en los dos idiomas.
func DatosRoleText(r authz.Role) idioma.Texto {
	switch r {
	case authz.RoleReader:
		return textos.CuentasDatosRolLector
	case authz.RoleContributor:
		return textos.CuentasDatosRolContribuidor
	case authz.RoleMaintainer:
		return textos.CuentasDatosRolMantenedor
	case authz.RoleOwner:
		return textos.CuentasDatosRolDueno
	}
	return textos.CuentasDatosRolSinAcceso
}

// datosFechaHora es vbase.FechaHora en el idioma de ctx.
func datosFechaHora(ctx context.Context, t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	return idioma.DiaHora(ctx, t.Local())
}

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
func (p RestoredProject) Where(ctx context.Context) string {
	var out []string
	if p.Row != nil {
		out = append(out, textos.CuentasDatosEnJighub.T(ctx))
	}
	if p.JigName != "" {
		out = append(out, textos.CuentasDatosEnJigComo.T(ctx, p.JigName))
	}
	return strings.Join(out, " "+textos.CuentasDatosY.T(ctx)+" ")
}

// AdminRestoredVM es la lista y, con Confirm, la confirmación de borrar los marcados.
type AdminRestoredVM struct {
	vbase.Page
	Rows       []RestoredProject
	Confirm    bool
	JigDown    bool
	Quarantine []vadmin.QuarantineRow // lo demás que ha vuelto y está apartado (cuarentena.go)
}
