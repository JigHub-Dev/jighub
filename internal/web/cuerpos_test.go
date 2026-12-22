package web_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"jighub/internal/tope"
)

// conPlazo anota el plazo de lectura que pone la ruta.
type conPlazo struct {
	*httptest.ResponseRecorder
	plazo time.Time
}

func (c *conPlazo) SetReadDeadline(t time.Time) error {
	c.plazo = t
	return nil
}

// mirado falla si se lee el cuerpo con memoria apartada y sin plazo: un cliente lento la retendría.
type mirado struct {
	t      *testing.T
	ruta   string
	r      io.Reader
	w      *conPlazo
	antes  int64
	leidos int
}

func (m *mirado) Read(b []byte) (int, error) {
	if tope.Heavy.Used() > m.antes && m.w.plazo.IsZero() {
		m.t.Errorf("%s: lee el cuerpo con memoria apartada y sin plazo", m.ruta)
		m.antes = tope.Heavy.Used()
	}
	n, err := m.r.Read(b)
	m.leidos += n
	return n, err
}

// Ninguna ruta con cuerpo grande retiene memoria sin plazo mientras lo lee.
func TestNingunaRutaApartaMemoriaSinPlazo(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	const formulario = "application/x-www-form-urlencoded"
	grande := strings.Repeat("a", 600<<10)
	for ruta, c := range map[string]struct{ tipo, cuerpo string }{
		"/equipo/jig/editar":        {formulario, "contenido=" + grande},
		"/equipo/jig/mover":         {formulario, "motivo=" + grande},
		"/equipo/jig/eliminar":      {formulario, "motivo=" + grande},
		"/equipo/jig/propuestas":    {formulario, "titulo=x&contenido=" + grande},
		"/equipo/jig/subir":         {"multipart/form-data; boundary=x", "--x\r\nContent-Disposition: form-data; name=\"f\"; filename=\"a\"\r\n\r\n" + grande + "\r\n--x--\r\n"},
		"/equipo/jig/subir/revisar": {"application/json", `{"x":"` + grande + `"}`},
	} {
		w := &conPlazo{ResponseRecorder: httptest.NewRecorder()}
		body := &mirado{t: t, ruta: ruta, r: strings.NewReader(c.cuerpo), w: w, antes: tope.Heavy.Used()}
		r := httptest.NewRequest(http.MethodPost, "http://localhost:8080"+ruta, body)
		r.ContentLength = int64(len(c.cuerpo))
		r.Header.Set("Content-Type", c.tipo)
		r.Header.Set("Origin", "http://localhost:8080")
		r.AddCookie(e.cookie)
		e.h.ServeHTTP(w, r)
		t.Logf("%s: %d, leídos %d", ruta, w.Code, body.leidos)
		if ruta == "/equipo/jig/editar" && body.leidos == 0 {
			t.Errorf("%s: no llegó a leer el cuerpo (%d): la prueba no mira nada", ruta, w.Code)
		}
	}
}
