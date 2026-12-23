package vcuentas

import (
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

// OrgDutiesVM es la pantalla de cargos.
type OrgDutiesVM struct {
	vbase.OrgVM
	CanEdit bool
	Rows    []store.ListOrgDutiesRow
	Mine    []string // los cargos de quien mira
}

func dutyLabel(duty string) string {
	if duty == authz.DutyBilling {
		return "Facturación"
	}
	return "Seguridad"
}

func dutyHelp(duty string) string {
	if duty == authz.DutyBilling {
		return "Ve y cambia el plan y la facturación."
	}
	return "Lee el resumen de seguridad, la auditoría y quién puede qué. No cambia nada."
}

// dutyLinks son las pantallas que abre un cargo.
func dutyLinks(slug, duty string) [][2]string {
	base := "/orgs/" + slug
	if duty == authz.DutyBilling {
		return [][2]string{{"Plan y facturación", base + "/facturacion"}}
	}
	return [][2]string{{"Resumen de seguridad", base + "/seguridad/resumen"}, {"Auditoría", base + "/auditoria"}, {"Contribuciones", base + "/contribuciones"}, {"Quién puede qué", base + "/accesos"}}
}
