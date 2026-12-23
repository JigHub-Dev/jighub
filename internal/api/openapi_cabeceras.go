package api

import (
	"net/http"
	"slices"
	"strings"
)

// Las cabeceras que la puerta común atiende en cualquier ruta, dichas en el documento OpenAPI para que un agente las encuentre:
// Idempotency-Key (idempotencia.go) e If-Match (condicional.go). Van solo en el JSON, no en los parámetros de Spec: de esos salen
// las firmas de los SDK.

// keyedElsewhere son las rutas de idemSkip que admiten la clave por su cuenta (commits.go).
var keyedElsewhere = []string{"/commits", "/restore", "/revert", "/reverts", "/graft"}

// gatewayHeaders añade a una operación las cabeceras que le valen. readable: su ruta tiene además un GET.
func gatewayHeaders(oa, resps map[string]any, op Op, readable bool, errContent any) {
	if op.Public {
		return
	}
	header := func(name, desc string) {
		ps, _ := oa["parameters"].([]any)
		oa["parameters"] = append(ps, map[string]any{"name": name, "in": "header", "required": false, "description": desc, "schema": map[string]any{"type": "string"}})
	}
	switch op.Method {
	case http.MethodPost:
		keyed := !idemSkip[op.Method+" "+op.Path] || slices.ContainsFunc(keyedElsewhere, func(end string) bool { return strings.HasSuffix(op.Path, end) })
		if keyed && op.Upload == "" {
			header("Idempotency-Key", "Repetir con la misma clave y el mismo cuerpo no duplica (10 minutos). Hasta 200 caracteres.")
		}
	case http.MethodPatch, http.MethodPut, http.MethodDelete:
		if readable && op.Upload == "" {
			header("If-Match", "El `ETag` del `GET` de esta misma ruta: si ya no es ese, 412 y no se escribe nada.")
			resps["412"] = map[string]any{"description": "Cambió desde tu `If-Match`.", "content": errContent}
		}
	}
}
