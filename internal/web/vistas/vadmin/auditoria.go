package vadmin

import (
	"jighub/internal/web/vistas/vbase"
	"net/url"
)

// AuditVM es la pantalla de auditoría de una organización (Org) o de toda la instalación (Org nil).
type AuditVM struct {
	vbase.Page
	Org       *vbase.OrgVM
	Base      string // «/orgs/acme/auditoria» o «/admin/auditoria»
	Rows      []vbase.AuditRow
	Form      AuditForm
	Actions   []vbase.AuditOption
	Active    bool   // hay algún filtro puesto
	MoreOpen  bool   // algún filtro de «Más filtros» está puesto
	Next      string // enlace a la página siguiente
	CSV       string
	JSONL     string
	ExportCap int
	Window    string
}

// AuditForm son los valores del formulario de filtros tal como se muestran.
type AuditForm struct{ Text, Action, Result, From, To, Actor, Kind, ID string }

var auditResults = []vbase.AuditOption{{Value: "", Label: "Cualquiera"}, {Value: "ok", Label: "Correcto"}, {Value: "denegado", Label: "Denegado"}, {Value: "error", Label: "Con error"}}

// query devuelve los filtros puestos como parámetros de URL, en orden fijo (sin la fecha inicial por defecto).
func (a AuditForm) Query(defaultFrom string) url.Values {
	v := url.Values{}
	put := func(k, val string) {
		if val != "" {
			v.Set(k, val)
		}
	}
	put("q", a.Text)
	put("accion", a.Action)
	put("resultado", a.Result)
	put("actor", a.Actor)
	put("tipo", a.Kind)
	put("id", a.ID)
	if a.From != defaultFrom {
		put("desde", a.From)
	}
	put("hasta", a.To)
	return v
}
