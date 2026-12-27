package terminal

// Cómo va una propuesta en una línea (las marcas de las listas) y sus versiones.

import (
	"strconv"
	"strings"
)

var (
	revisionEnLista = map[string]string{
		"request_changes":  "cambios pedidos",
		"approve":          "con visto bueno",
		"approve_outdated": "visto bueno de una versión anterior",
		"agent_only":       "solo la aprobó un agente",
	}
	comprobacionEnLista = map[string]string{
		"conflict": "ya no entra limpia",
		"failed":   "verificación en rojo",
		"pending":  "verificando",
		"passed":   "en verde",
	}
)

// marcasDePropuesta dice en palabras la revisión y la comprobación de una propuesta de una lista; vacío si no hay nada.
func (p *peticion) marcasDePropuesta(revision, comprobacion string) string {
	var out []string
	for _, x := range []string{p.tr(revisionEnLista[revision]), p.tr(comprobacionEnLista[comprobacion])} {
		if x != "" {
			out = append(out, x)
		}
	}
	return strings.Join(out, ", ")
}

type versionDePropuesta struct {
	Version int    `json:"version"`
	BaseTx  uint64 `json:"base_tx"`
	By      string `json:"by"`
	Note    string `json:"note"`
	Added   int    `json:"added"`
	Removed int    `json:"removed"`
}

// versionesDePropuesta pinta las últimas versiones; con una sola no hay historia que contar.
func (p *peticion) versionesDePropuesta(list []versionDePropuesta) {
	if len(list) < 2 {
		return
	}
	p.di("Versiones:")
	for _, v := range list[max(len(list)-10, 0):] {
		nota := ""
		if v.Note != "" {
			nota = linea(v.Note)
		}
		p.di("  %s", partes("v"+strconv.Itoa(v.Version), arroba(v.By), p.tr("sobre @")+strconv.FormatUint(v.BaseTx, 10), "+"+strconv.Itoa(v.Added)+" -"+strconv.Itoa(v.Removed), nota))
	}
}
