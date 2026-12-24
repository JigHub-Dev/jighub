package web_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/ritmo"
)

const edPost = "http://localhost:8080/equipo/jig/editar"

// espia cuenta lo que el servidor lee del cuerpo.
type espia struct {
	r      *strings.Reader
	leidos int
}

func (s *espia) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	s.leidos += n
	return n, err
}

func (e *env) postEditor(body *espia, contentType string) *httptest.ResponseRecorder {
	return e.postEditorFrom("192.0.2.1", body, contentType)
}

func (e *env) postEditorFrom(ip string, body *espia, contentType string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, edPost, body)
	r.RemoteAddr = ip + ":1234"
	r.ContentLength = int64(body.r.Len())
	r.Header.Set("Content-Type", contentType)
	r.Header.Set("Origin", "http://localhost:8080")
	if e.cookie != nil {
		r.AddCookie(e.cookie)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

// Ataque: 8 MiB con «accion=editar», que antes se pintaban enteros en la respuesta. Lo que pasa de 1 MiB no se pinta.
func TestEditorRefusesOversizedContentBeforeRendering(t *testing.T) {
	e, _ := newEdEnv(t)
	huge := strings.Repeat("A", 2<<20)
	for _, accion := range []string{"editar", "vista", "cambios", "guardar", "otra"} {
		w := e.postForm(t, "/equipo/jig/editar", url.Values{"accion": {accion}, "ruta": {"README.md"}, "contenido": {huge}})
		if w.Code != http.StatusRequestEntityTooLarge || w.Body.Len() > 100<<10 {
			t.Errorf("%s: %d con %d bytes", accion, w.Code, w.Body.Len())
		}
	}
	w := e.postForm(t, "/equipo/jig/editar", url.Values{"accion": {"editar"}, "ruta": {"a.txt"}, "notas": {huge}})
	if w.Code != http.StatusRequestEntityTooLarge || w.Body.Len() > 100<<10 {
		t.Errorf("notas enormes: %d con %d bytes", w.Code, w.Body.Len())
	}
}

// Sin permiso el formulario no se lee.
func TestEditorChecksPermissionBeforeReadingTheBody(t *testing.T) {
	e, _ := newEdEnv(t)
	e.cookie = nil
	body := &espia{r: strings.NewReader("accion=editar&contenido=" + strings.Repeat("A", 2<<20))}
	if w := e.postEditor(body, "application/x-www-form-urlencoded"); w.Code == http.StatusOK || body.leidos != 0 {
		t.Errorf("sin sesión: %d, %d bytes leídos", w.Code, body.leidos)
	}
}

// El límite por persona vale para cualquier acción y se aplica sin leer el formulario. Los envíos cambian de dirección cada
// 500: el tope por IP (600 por minuto, seguridad.go) no llega a saltar, así que el 429 es el de la persona, venga de donde venga.
func TestEditorLimitsEveryActionBeforeReadingTheBody(t *testing.T) {
	// Los 720 llegan en menos de un minuto: se sube el cupo general de la cuenta (600 por minuto), que si no saltaría
	// antes que el del editor, que es de 10 minutos.
	e, _ := newEdEnv(t, func(pool *pgxpool.Pool) {
		if err := ritmo.Set(context.Background(), pool, ritmo.Web, 2000, nil); err != nil {
			t.Fatal(err)
		}
	})
	// Varios a la vez: el tope cuenta envíos, no el orden en que llegan, y el 721 va solo, después de todos.
	var next atomic.Int64
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for i := int(next.Add(1)) - 1; i < 720; i = int(next.Add(1)) - 1 {
				if w := e.postEditorFrom(fmt.Sprintf("198.51.100.%d", 1+i/500), &espia{r: strings.NewReader("x")}, "text/plain"); w.Code != http.StatusUnsupportedMediaType {
					t.Errorf("envío %d: %d", i, w.Code)
					return
				}
			}
		})
	}
	wg.Wait()
	if t.Failed() {
		return
	}
	body := &espia{r: strings.NewReader("accion=editar&contenido=" + strings.Repeat("A", 2<<20))}
	w := e.postEditorFrom("198.51.100.200", body, "application/x-www-form-urlencoded")
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") == "" || body.leidos != 0 ||
		!strings.Contains(w.Body.String(), "envíos del editor cada 10 minutos") {
		t.Errorf("envío 721: %d, %d bytes leídos", w.Code, body.leidos)
	}
}

// Ningún camino del editor escribe una ruta con caracteres invisibles.
func TestEditorRejectsHiddenRunesInPaths(t *testing.T) {
	e, _ := newEdEnv(t)
	for _, name := range []string{"a\u200b.txt", "docs/\u202egpj.exe"} {
		w := e.postForm(t, "/equipo/jig/editar", edForm("guardar", 2, "", "", name, "hola\n", "nuevo"))
		if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "invisibles") {
			t.Errorf("%q: %d", name, w.Code)
		}
	}
}

// La huella vuelve pintada en un campo oculto: sin tope, «editar» devolvía megas.
func TestEditorRefusesOversizedHash(t *testing.T) {
	e, _ := newEdEnv(t)
	w := e.postForm(t, "/equipo/jig/editar", edForm("editar", 2, strings.Repeat("a", 2<<20), "README.md", "README.md", "hola\n", ""))
	if w.Code != http.StatusRequestEntityTooLarge || w.Body.Len() > 100<<10 {
		t.Errorf("huella enorme: %d con %d bytes", w.Code, w.Body.Len())
	}
}
