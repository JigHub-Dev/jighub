package vcuentas

import (
	"context"
	"strings"

	"jighub/internal/idioma"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// accessLine es accessLineIn en español, para quien todavía no pasa el contexto.
func accessLine(rows []vbase.TeamAccessRow) string {
	return accessLineIn(idioma.Con(context.Background(), string(idioma.ES)), rows)
}

// accessLineIn dice en una frase a qué se llega: «proyecto (rol), …».
func accessLineIn(ctx context.Context, rows []vbase.TeamAccessRow) string {
	if len(rows) == 0 {
		return textos.CuentasEmpresaEquipoSinProyectos.T(ctx)
	}
	parts := make([]string, len(rows))
	for i, r := range rows {
		parts[i] = r.Name + " (" + roleName(ctx, r.Role) + ")"
	}
	return strings.Join(parts, ", ") + "."
}

// teamDeleteWarning es teamDeleteWarningIn en español, para quien todavía no pasa el contexto.
func teamDeleteWarning(vm *vbase.TeamVM) string {
	return teamDeleteWarningIn(idioma.Con(context.Background(), string(idioma.ES)), vm)
}

// teamDeleteWarningIn es lo que pregunta el botón de borrar.
func teamDeleteWarningIn(ctx context.Context, vm *vbase.TeamVM) string {
	msg := textos.CuentasEmpresaEquipoBorrarAviso.T(ctx)
	if len(vm.Children) > 0 {
		var names []string
		for _, c := range vm.Children {
			names = append(names, c.Name)
		}
		msg += " " + textos.CuentasEmpresaEquipoSubequipos.T(ctx, strings.Join(names, ", "))
	}
	return msg + " " + textos.CuentasEmpresaEquipoBorrarlo.T(ctx)
}
