package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// El tope de las órdenes que más repite un agente: cuántas peticiones hace cada una y cuáles salen a la vez. Con aLaVez, el
// servidor no contesta ninguna hasta tenerlas todas: si una esperara a otra, no llegarían.
func TestLasOrdenesMasRepetidasNoEsperanDeMas(t *testing.T) {
	cuerpos := map[string]string{
		"/api/v1/user/resume":             `{"agent":"bot"}`,
		"/api/v1/proposals":               `{"data":[]}`,
		"/api/v1/user/waiting":            `{"items":[],"total":0}`,
		"/api/v1/user/notifications":      `{"data":[]}`,
		"/api/v1/search/issues":           `{"data":[]}`,
		"/api/v1/user/queue/next":         `{"taken":false}`,
		"/api/v1/projects/o/p/queue/next": `{"taken":false}`,
		"/api/v1/projects/o/p/issues/1":   `{"number":1,"title":"T","state":"open","author":{"handle":"ana"}}`,
		"/api/v1/projects/o/p/relations":  `{"data":[{"relation":"member","label":"Miembro"}]}`,
	}
	for _, c := range []struct {
		orden  string
		tope   int
		aLaVez bool
	}{
		{"estado", 4, true},
		{"retomar", 2, true},
		{"retomar --agente bot", 1, false},
		{"espera-por-mi", 1, false},
		{"cola siguiente", 1, false},
		{"cola tomar o/p", 1, false},
		{"issue ver o/p 1", 1, false},
		{"issue ver o/p 1 --json", 1, false},
	} {
		var mu sync.Mutex
		var pedidas []string
		todas := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			pedidas = append(pedidas, r.Method+" "+r.URL.Path)
			if len(pedidas) == c.tope {
				close(todas)
			}
			mu.Unlock()
			if c.aLaVez {
				select {
				case <-todas:
				case <-time.After(5 * time.Second):
					t.Errorf("%s: %s esperó sola: las demás no salieron a la vez", c.orden, r.URL.Path)
				}
			}
			_, _ = io.WriteString(w, cuerpos[r.URL.Path])
		}))
		code, _, errs := correr(conSesion(t, srv.URL), strings.Fields(c.orden)...)
		srv.Close()
		if code != salidaBien || len(pedidas) != c.tope {
			t.Errorf("%s: salida %d %s, peticiones %v (tope %d)", c.orden, code, errs, pedidas, c.tope)
		}
	}
}
