package api

// El freno común de lo caro de Código (internal/sobrecarga, docs/diseno/FRENO-DE-CODIGO.md) en la API, y por ella en MCP y
// jh: las rutas de codeRoutes toman sitio y plazo, y las peticiones idénticas que llegan juntas se hacen una vez.

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"io"
	"maps"
	"net/http"
	"slices"
	"strconv"

	"jighub/internal/sobrecarga"
)

const codeProject = "GET /api/v1/projects/{org}/{project}"

// codeRoutes son las lecturas caras de Código. El archivo del código no está: tiene sus puestos y no lleva plazo.
var codeRoutes = map[string]bool{
	"GET /api/v1/search/code":                    true,
	"GET /api/v1/search/files":                   true,
	"GET /api/v1/search/definition":              true,
	"GET /api/v1/search/symbols":                 true,
	"GET /api/v1/search/uses":                    true,
	"GET /api/v1/search/impact":                  true,
	"GET /api/v1/search/changes":                 true,
	"GET /api/v1/orgs/{org}/dependency-alerts":   true,
	"GET /api/v1/orgs/{org}/dependency-map":      true,
	"GET /api/v1/orgs/{org}/dependency-usage":    true,
	"GET /api/v1/orgs/{org}/security-overview":   true,
	codeProject + "/files":                       true,
	codeProject + "/languages":                   true,
	codeProject + "/related-files":               true,
	codeProject + "/related-tests":               true,
	codeProject + "/replace":                     true,
	codeProject + "/symbols":                     true,
	codeProject + "/symbols/outline":             true,
	codeProject + "/symbols/definition":          true,
	codeProject + "/symbols/calls":               true,
	codeProject + "/symbols/source":              true,
	codeProject + "/todos":                       true,
	codeProject + "/line-mentions":               true,
	codeProject + "/why":                         true,
	codeProject + "/dependencies":                true,
	codeProject + "/dependencies/status":         true,
	codeProject + "/dependencies/alerts":         true,
	codeProject + "/dependencies/sbom":           true,
	codeProject + "/dependencies/review":         true,
	codeProject + "/dependencies/dependents":     true,
	codeProject + "/changes/{tx}/diff":           true,
	codeProject + "/changes/{tx}/patch":          true,
	codeProject + "/changes/{tx}/review-summary": true,
	codeProject + "/changes/{tx}/weakened-tests": true,
	codeProject + "/proposals/{number}/diff":     true,
	codeProject + "/approvals/{id}/diff":         true,
	codeProject + "/compare":                     true,
	codeProject + "/compare/patch":               true,
	codeProject + "/compare/review-summary":      true,
	codeProject + "/context":                     true,
	codeProject + "/blame":                       true,
	codeProject + "/line-history":                true,
	codeProject + "/text-history":                true,
	codeProject + "/deleted-files":               true,
	codeProject + "/size":                        true,
	codeProject + "/most-changed":                true,
	codeProject + "/path-authors":                true,
	codeProject + "/attempts":                    true,
	codeProject + "/former-names":                true,
	codeProject + "/codeowners":                  true,
	codeProject + "/config-check":                true,
	codeProject + "/link-check":                  true,
	codeProject + "/stale-docs":                  true,
	comparisonRoute:                              true,
	comparisonSummaryRoute:                       true,
}

// Lo que cambia de una petición a otra sin cambiar la respuesta. Todo lo demás, la credencial incluida, va en la clave.
var volatileHeaders = map[string]bool{"X-Request-Id": true, "Traceparent": true, "Tracestate": true, "Content-Length": true, "Connection": true}

// flightKey identifica una petición entera: quién la hace y con qué, y qué pide. Dos credenciales distintas nunca comparten
// respuesta, aunque sean de la misma cuenta.
func flightKey(r *http.Request, c caller) string {
	h := sha256.New()
	add := func(s string) { _, _ = io.WriteString(h, strconv.Itoa(len(s))+":"+s) }
	add(r.Method)
	add(r.Host)
	add(r.URL.EscapedPath())
	add(r.URL.RawQuery)
	add(c.actor.ID.String())
	if c.token != nil {
		add(c.token.Token.ID.String())
		add(c.token.Audience)
	}
	add(c.ip)
	for _, k := range slices.Sorted(maps.Keys(r.Header)) {
		if volatileHeaders[k] {
			continue
		}
		add(k)
		add(strconv.Itoa(len(r.Header[k])))
		for _, v := range r.Header[k] {
			add(v)
		}
	}
	return string(h.Sum(nil))
}

// braked pone el freno a las rutas de codeRoutes; a las demás no les hace nada.
func (a *API) braked(h handler) handler {
	return func(w http.ResponseWriter, r *http.Request, c caller) {
		b, buffered := w.(*bufWriter)
		if !buffered || (r.Method != http.MethodGet && r.Method != http.MethodHead) || !codeRoutes[r.Pattern] {
			h(w, r, c)
			return
		}
		brake := sobrecarga.Code
		answer, publish, err := brake.Join(r.Context(), flightKey(r, c))
		if err != nil {
			fail(w, http.StatusServiceUnavailable, "server_busy", "La petición tardó demasiado.")
			return
		}
		if answer != nil {
			maps.Copy(b.h, answer.Header)
			b.status, b.shared = http.StatusOK, answer.Body
			return
		}
		if publish != nil {
			defer publish(nil) // un pánico o un fallo no deja a nadie esperando
		}
		ctx, release, err := brake.Enter(r.Context())
		if err != nil {
			failBrake(w, err)
			return
		}
		defer release()
		before := b.h.Clone()
		h(w, r.WithContext(ctx), c)
		if b.sent {
			return
		}
		if sobrecarga.TimedOut(ctx) && (b.status >= http.StatusInternalServerError || b.status == 0 && b.body.Len() == 0) {
			b.body.Reset()
			b.status = 0
			b.h.Del("ETag")
			b.h.Del("Cache-Control")
			b.h.Set("Retry-After", strconv.Itoa(waitSeconds(sobrecarga.RetryAfter)))
			fail(w, http.StatusServiceUnavailable, "server_busy", brake.TimeoutMessage())
			return
		}
		// Con el contexto muerto lo armado puede estar a medias (una búsqueda cortada es un 200): no se reparte.
		if publish == nil || ctx.Err() != nil || b.status != 0 && b.status != http.StatusOK || b.body.Len() == 0 || b.body.Len() > sobrecarga.MaxShared {
			return
		}
		added := http.Header{}
		for k, v := range b.h {
			if !slices.Equal(v, before[k]) {
				added[k] = slices.Clone(v)
			}
		}
		publish(&sobrecarga.Answer{Header: added, Body: bytes.Clone(b.body.Bytes())})
	}
}

// failBrake contesta a quien no cupo: 429 con Retry-After.
func failBrake(w http.ResponseWriter, err error) {
	var busy *sobrecarga.BusyError
	if !errors.As(err, &busy) { // la petición se canceló o venció mientras hacía cola
		fail(w, http.StatusServiceUnavailable, "server_busy", "La petición tardó demasiado.")
		return
	}
	failCap(w, http.StatusTooManyRequests, "rate_limited", busy.Error(),
		capDetails{Resource: "concurrent_code_queries", Limit: int64(busy.Limit), RetryAfter: waitSeconds(busy.RetryIn())})
}
