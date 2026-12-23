package api

import "jighub/internal/authz"

// Documentación OpenAPI de «qué cambió desde tu última visita» (tronco_visita.go).
func init() {
	for k, v := range map[string]opDoc{
		"GET " + trunkVisitRoute: {Tag: tTronco, Summary: "Qué cambió en el tronco desde tu última visita", Perm: authz.ProjectRead, Resp: trunkVisitJSON{},
			Desc: "No mueve la marca. Sin visita anterior no viene `last_seen_at` y no hay novedades. Lo que entraste tú no cuenta."},
		"POST " + trunkVisitRoute: {Tag: tTronco, Summary: "Dar el tronco por visto", Perm: authz.ProjectRead, NoContent: true,
			Desc: "La próxima consulta cuenta desde ahora."},
	} {
		docs[k] = v
	}
}
