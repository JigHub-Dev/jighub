package web_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"jighub/internal/jigd"
)

// Con las pruebas en rojo y ningún verde anterior jig no abre incidente: manda `blocked`. Ninguna pantalla dice que va bien ni
// que está en cola, en ninguno de los dos idiomas. Con un jig que no lo manda, o con un verde anterior, todo como antes.
func TestSinVerdeNunca(t *testing.T) {
	const (
		es  = "Las pruebas fallan y todavía no hay ningún punto bueno"
		en  = "The tests fail and there is no good point yet"
		why = "nunca hubo un @verde y las pruebas tampoco pasan en @1, el primer cambio con orden de prueba: no se puede saber"
	)
	for _, c := range []struct {
		name    string
		blocked any
		green   any
		want    bool
	}{
		{"nunca hubo verde", map[string]any{"tip": 3, "why": why}, nil, true},
		{"un jig que no manda blocked", nil, nil, false},
		{"otro bloqueo", map[string]any{"tip": 3, "why": "no hay batería que correr"}, nil, false},
		{"con verde anterior", map[string]any{"tip": 3, "why": why}, map[string]any{"tx": 1, "scope": "full", "time_ms": 1797865682778}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			e.login(t)
			var green any
			if c.green != nil {
				green = 1
			}
			lastJigd.mu.Lock()
			lastJigd.hook = func(op string, args map[string]any) (any, *jigd.Error, bool) {
				switch op {
				case "folders":
					return map[string]any{"project": "jig", "tip": 3, "folders": []any{}, "trunk": map[string]any{"tip": 3, "green": green, "green_full": green,
						"green_scope": nil, "incident": nil, "unfull": 3, "unverified": 3, "verifying": false}}, nil, true
				case "verify_status":
					return map[string]any{"enabled": true, "mode": "continuous", "tip": 3, "green": c.green, "green_full": c.green, "incident": nil,
						"reverts": []any{}, "blocked": c.blocked, "updated_ms": time.Now().UnixMilli()}, nil, true
				}
				return nil, nil, false
			}
			lastJigd.mu.Unlock()
			page := func(path, lang string) string {
				t.Helper()
				r := httptest.NewRequest(http.MethodGet, "http://localhost:8080"+path, nil)
				r.AddCookie(e.cookie)
				r.Header.Set("Accept-Language", lang)
				w := httptest.NewRecorder()
				e.h.ServeHTTP(w, r)
				return expect(t, w, http.StatusOK)
			}
			for _, path := range []string{"/?trozo=arriba", "/equipo/jig/tronco", "/equipo/jig/verificacion", "/equipo/jig/estado", "/equipo/jig/cambio/1"} {
				for lang, text := range map[string]string{"es": es, "en": en} {
					got := page(path, lang)
					if strings.Contains(got, text) != c.want {
						t.Errorf("%s (%s): dice que no hay punto bueno = %v, y tocaba %v", path, lang, !c.want, c.want)
					}
					if c.want && (strings.Contains(got, "En cola: todavía no") || strings.Contains(got, "Queued: it hasn") || strings.Contains(got, "Va bien.") || strings.Contains(got, "All good.")) {
						t.Errorf("%s (%s): sigue diciendo que va bien o que está en cola", path, lang)
					}
				}
			}
			if !c.want && c.green == nil {
				if got := page("/equipo/jig/cambio/1", "es"); !strings.Contains(got, "En cola: todavía no") {
					t.Error("sin blocked el cambio tiene que decir lo de siempre")
				}
			}
		})
	}
}
