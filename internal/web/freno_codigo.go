package web

// El freno común de lo caro de Código (internal/sobrecarga, docs/diseno/FRENO-DE-CODIGO.md) en la web: las páginas de
// codePages toman sitio y plazo antes de su puerta (memoria, hueco de búsqueda). Aquí no se juntan peticiones idénticas: cada
// página lleva lo de su sesión (nonce, CSRF, avisos).

import (
	"context"
	"errors"
	"net/http"

	"jighub/internal/sobrecarga"
	"jighub/internal/textos"
)

// codePages son los patrones de las páginas caras de Código, de s.projects y s.global. Las descargas no están: tienen sus
// puestos y no llevan plazo.
var codePages = map[string]bool{
	"GET /buscar/codigo":                                true,
	"GET /{org}/{proj}/simbolos/llamadas":               true,
	"GET /buscar/cambios":                               true,
	"GET /buscar/usos":                                  true,
	"GET /buscar/definicion":                            true,
	"GET /buscar/afectados":                             true,
	"GET /buscar/simbolos":                              true,
	"GET /{org}/{proj}/buscar":                          true,
	"GET /{org}/{proj}/por-hacer":                       true,
	"GET /{org}/{proj}/hablan/{path...}":                true,
	"GET /{org}/{proj}/porque/{path...}":                true,
	"GET /{org}/{proj}/debajo":                          true,
	"GET /{org}/{proj}/historia-lineas/{path...}":       true,
	"GET /{org}/{proj}/quien-puso":                      true,
	"GET /{org}/{proj}/quien-puso/{path...}":            true,
	"GET /{org}/{proj}/borrados":                        true,
	"GET /{org}/{proj}/borrados/{path...}":              true,
	"GET /{org}/{proj}/peso":                            true,
	"GET /{org}/{proj}/peso/{path...}":                  true,
	"GET /{org}/{proj}/mas-cambiados":                   true,
	"GET /{org}/{proj}/mas-cambiados/{path...}":         true,
	"GET /{org}/{proj}/comparar/{range}":                true,
	"GET /{org}/{proj}/comparar-con":                    true,
	"GET /{org}/{proj}/comparar-con/diff.json":          true,
	"GET /{org}/{proj}/comparar-con/resumen.json":       true,
	"GET /{org}/{proj}/diff-rango/{range}":              true,
	"GET /{org}/{proj}/diff-rango/{range}/resumen.json": true,
	"GET /{org}/{proj}/cambio/{tx}/diff.json":           true,
	"GET /{org}/{proj}/cambio/{tx}/resumen.json":        true,
	"GET /{org}/{proj}/simbolos":                        true,
	"GET /{org}/{proj}/simbolos/archivo/{path...}":      true,
	"GET /{org}/{proj}/simbolos/definiciones":           true,
	"GET /{org}/{proj}/simbolos/referencias":            true,
	"GET /{org}/{proj}/simbolos/nombres":                true,
	"GET /{org}/{proj}/dependencias":                    true,
	"GET /{org}/{proj}/dependencias/sbom":               true,
	"GET /{org}/{proj}/dependencias/revision":           true,
	"GET /{org}/{proj}/dependencias/dependientes":       true,
	"GET /orgs/{org}/dependencias/mapa":                 true,
	"GET /{org}/{proj}/reemplazar":                      true,
	"POST /{org}/{proj}/reemplazar":                     true,
	"GET /orgs/{org}/dependencias":                      true,
	"GET /orgs/{org}/dependencias/uso":                  true,
	"GET /orgs/{org}/seguridad-de-proyectos":            true,
	"GET /orgs/{org}/reemplazar":                        true,
	"POST /orgs/{org}/reemplazar":                       true,
}

// braked atiende r con mux, con el freno puesto si es una de codePages.
func (s *Server) braked(mux *http.ServeMux, w http.ResponseWriter, r *http.Request) {
	if _, pattern := mux.Handler(r); !codePages[pattern] {
		mux.ServeHTTP(w, r)
		return
	}
	ctx, release, err := sobrecarga.Code.Enter(r.Context())
	if err != nil {
		var busy *sobrecarga.BusyError
		if r.Context().Err() == nil && errors.As(err, &busy) {
			rateReply(w, r, busy.RetryIn(), busy.Error())
			s.fail(w, r, http.StatusTooManyRequests, textos.CodigoAnalisisPesadas.T(r.Context()), busy.Mensaje(r.Context()))
		}
		return
	}
	defer release()
	mux.ServeHTTP(w, r.WithContext(ctx))
}

// afterTimeout es r sin el plazo ya vencido, para poder pintar la respuesta; con el plazo sin vencer, r tal cual.
func afterTimeout(r *http.Request) *http.Request {
	if !sobrecarga.TimedOut(r.Context()) {
		return r
	}
	return r.WithContext(context.WithoutCancel(r.Context()))
}
