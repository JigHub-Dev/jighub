package vcuentas

import (
	"context"

	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// OrgDutiesVM es la pantalla de cargos.
type OrgDutiesVM struct {
	vbase.OrgVM
	CanEdit bool
	Rows    []store.ListOrgDutiesRow
	Mine    []string // los cargos de quien mira
}

func dutyLabel(ctx context.Context, duty string) string {
	if duty == authz.DutyBilling {
		return textos.CuentasEmpresaCargoFacturacion.T(ctx)
	}
	return textos.CuentasEmpresaCargoSeguridad.T(ctx)
}

func dutyHelp(ctx context.Context, duty string) string {
	if duty == authz.DutyBilling {
		return textos.CuentasEmpresaCargoFactAyuda.T(ctx)
	}
	return textos.CuentasEmpresaCargoSegAyuda.T(ctx)
}

// dutyLinks son las pantallas que abre un cargo.
func dutyLinks(ctx context.Context, slug, duty string) [][2]string {
	base := "/orgs/" + slug
	if duty == authz.DutyBilling {
		return [][2]string{{textos.CuentasEmpresaCargoPlan.T(ctx), base + "/facturacion"}}
	}
	return [][2]string{{textos.CuentasEmpresaCargoResumen.T(ctx), base + "/seguridad/resumen"}, {textos.CuentasEmpresaCargoAuditoria.T(ctx), base + "/auditoria"}, {textos.CuentasEmpresaCargoContrib.T(ctx), base + "/contribuciones"}, {textos.CuentasEmpresaCargoQuienPuede.T(ctx), base + "/accesos"}}
}
