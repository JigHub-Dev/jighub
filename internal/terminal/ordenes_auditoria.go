package terminal

// «jh auditoria» y «jh instalacion auditoria»: buscar y exportar la auditoría de una organización o de la instalación
// (internal/api/auditoria_registro.go).

import (
	"encoding/json"
	"net/url"
	"strings"
)

const optAuditoria = "[--buscar T] [--accion A] [--actor U] [--resultado ok|denegado|error] [--tipo K] [--id I] [--desde F] [--hasta F]"

var filtrosAuditoria = []string{"buscar", "accion", "actor", "resultado", "tipo", "id", "desde", "hasta"}

func ordenesAuditoria() []orden {
	const soloAdministra = " Solo quien administra la instalación, con un token sin recortar que\nlleve marcado org.audit.read."
	return []orden{
		{ruta: "instalacion auditoria exportar", opts: optAuditoria + " [--csv]", valores: filtrosAuditoria, marcas: []string{"csv"}, hacer: (*peticion).instalacionAuditoriaExportar,
			ayuda: "Saca la auditoría de toda la instalación que cumple los filtros en JSON Lines (o con --csv), para guardarla redirigiendo. La\ndescarga queda anotada." + soloAdministra},
		{ruta: "instalacion auditoria", opts: optAuditoria + " " + optPagina, valores: append(append([]string{}, filtrosAuditoria...), paginadas...), hacer: (*peticion).instalacionAuditoria,
			ayuda: "Lo que pasó en toda la instalación, lo más nuevo primero. Sin --desde, los últimos 30 días. Fechas AAAA-MM-DD." + soloAdministra},
		{ruta: "auditoria exportar", args: "<organización>", opts: optAuditoria + " [--csv]", n: 1, valores: filtrosAuditoria, marcas: []string{"csv"}, hacer: (*peticion).auditoriaExportar,
			ayuda: "Saca la auditoría que cumple los filtros en JSON Lines (o con --csv), para guardarla redirigiendo. La descarga queda\nanotada. Solo dueños; el permiso org.audit.read se marca."},
		{ruta: "auditoria ver", args: "<organización>", opts: optAuditoria + " " + optPagina, n: 1, valores: append(append([]string{}, filtrosAuditoria...), paginadas...), hacer: (*peticion).auditoriaVer,
			ayuda: "Lo que pasó en la organización, lo más nuevo primero: quién, qué, sobre qué y desde dónde. Sin --desde, los últimos 30\ndías. Fechas AAAA-MM-DD. Solo dueños; el permiso org.audit.read se marca."},
	}
}

func (p *peticion) filtrosDeAuditoria(q url.Values) {
	for flag, name := range map[string]string{"buscar": "q", "accion": "action", "actor": "actor", "tipo": "resource_kind", "id": "resource_id", "desde": "from", "hasta": "until"} {
		if v := p.valores[flag]; v != "" {
			q.Set(name, v)
		}
	}
	if v := p.valores["actor"]; v != "" {
		q.Set("actor", strings.TrimPrefix(v, "@"))
	}
	switch v := p.valores["resultado"]; v {
	case "":
	case "denegado":
		q.Set("result", "denied")
	default:
		q.Set("result", v)
	}
}

const rutaAuditoriaInstalacion = "/api/v1/instance/audit-log"

func (p *peticion) auditoriaVer() error {
	ruta, err := p.rutaOrg("/audit-log")
	if err != nil {
		return err
	}
	return p.pintarAuditoria(ruta)
}

func (p *peticion) instalacionAuditoria() error { return p.pintarAuditoria(rutaAuditoriaInstalacion) }

func (p *peticion) pintarAuditoria(ruta string) error {
	q, err := p.pagina()
	if err != nil {
		return err
	}
	p.filtrosDeAuditoria(q)
	return lista(p, ruta, q, "Nada cumple esos filtros.", func(e struct {
		At           string         `json:"at"`
		Org          string         `json:"org"`
		Actor        string         `json:"actor"`
		ActorKind    string         `json:"actor_kind"`
		Action       string         `json:"action"`
		ResourceKind string         `json:"resource_kind"`
		ResourceID   string         `json:"resource_id"`
		Result       string         `json:"result"`
		IP           string         `json:"ip"`
		Detail       map[string]any `json:"detail"`
	}) {
		quien, resultado, detalle := e.ActorKind, "", ""
		if e.Actor != "" {
			quien = "@" + e.Actor
		}
		if e.Result != "ok" {
			resultado = p.enClaro(e.Result)
		}
		if len(e.Detail) > 0 {
			b, _ := json.Marshal(e.Detail)
			detalle = string(b)
		}
		p.di("%s", partes(linea(e.At), linea(e.Org), linea(quien), linea(e.Action), linea(strings.TrimSpace(e.ResourceKind+" "+e.ResourceID)), linea(resultado), linea(e.IP), linea(detalle)))
	})
}

func (p *peticion) auditoriaExportar() error {
	ruta, err := p.rutaOrg("/audit-log/export")
	if err != nil {
		return err
	}
	return p.bajarAuditoria(ruta)
}

func (p *peticion) instalacionAuditoriaExportar() error {
	return p.bajarAuditoria(rutaAuditoriaInstalacion + "/export")
}

func (p *peticion) bajarAuditoria(ruta string) error {
	q := url.Values{"format": {"jsonl"}}
	if p.marcas["csv"] {
		q.Set("format", "csv")
	}
	p.filtrosDeAuditoria(q)
	return p.bajarCortable(ruta, q, p.tr("Son las más recientes: para el resto, repite con --hasta (y --desde) por tramos."))
}
