package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"jighub/internal/enlaceweb"
)

// Cada clase de enlace se lee con una orden que existe, con opciones que esa orden tiene.
func TestCadaEnlaceSeLeeConUnaOrden(t *testing.T) {
	const s = "https://hub.example.com"
	for _, ruta := range []string{
		"/o/p", "/o/p/archivo/@7/a.go#L2", "/o/p/arbol/@7/docs", "/o/p/cambio/3", "/o/p/cambio/3#archivo=a.go", "/o/p/cambio/3#c-ab",
		"/o/p/cambio/3/sugerencias", "/o/p/historia/a.go", "/o/p/tronco", "/o/p/comparar/@3..@9", "/o/p/comparar/v1@3..v2@9",
		"/o/p/propuestas", "/o/p/propuestas/4", "/o/p/propuestas/4#c-ab", "/o/p/propuestas/4/sugerencias", "/o/p/issues", "/o/p/issues/3",
		"/o/p/discusiones", "/o/p/discusiones/5", "/o/p/wiki", "/o/p/wiki/inicio", "/o/p/wiki/inicio/historia", "/o/p/tareas",
		"/o/p/tareas/ejecuciones", "/o/p/tareas/ejecuciones/ab-12", "/o/p/tareas/ejecuciones/ab-12/registro", "/o/p/verificacion",
		"/o/p/verificacion/prueba?nombre=x", "/o/p/buscar?q=x", "/o/p/versiones", "/o/p/versiones/v1", "/o/p/hitos", "/o/p/hitos/ab-12",
		"/o/p/despliegues/ab-12", "/o/p/incidentes", "/o/p/incidentes/7", "/o/p/incidentes/7/informe", "/fragmentos/AbCdEfGhIjKlMnOpQrStUv",
		"/issues?q=x", "/propuestas", "/buscar/codigo?q=x&re=1", "/buscar/cambios?q=x", "/buscar?tipo=wiki&q=clave", "/buscar?tipo=discusiones&q=x",
	} {
		e, err := enlaceweb.Leer(s, s+ruta)
		if err != nil {
			t.Errorf("%s: %v", ruta, err)
			continue
		}
		l, err := lecturaDe(e)
		if err != nil {
			t.Errorf("%s: %v", ruta, err)
			continue
		}
		i := slices.IndexFunc(ordenes(), func(o orden) bool { return o.ruta == l.orden })
		if i < 0 {
			t.Errorf("%s: no hay orden «%s»", ruta, l.orden)
			continue
		}
		o := ordenes()[i]
		for nombre := range l.valores {
			if !slices.Contains(o.valores, nombre) {
				t.Errorf("%s: «%s» no tiene --%s", ruta, l.orden, nombre)
			}
		}
		for _, marca := range l.marcas {
			if !slices.Contains(o.marcas, marca) {
				t.Errorf("%s: «%s» no tiene --%s", ruta, l.orden, marca)
			}
		}
		if len(l.args) < o.n || len(l.args) > o.n+o.mas {
			t.Errorf("%s: «%s» con %q", ruta, l.orden, l.args)
		}
	}
}

// «jh leer» lee lo que apunta un enlace copiado de la web, y solo del servidor de la sesión.
func TestLeerUnEnlaceDeLaWeb(t *testing.T) {
	var pedido string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pedido = r.URL.Path + "?" + r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"path":"a.go","tx":7,"kind":"file","encoding":"utf-8","content":"uno\ndos\ntres\n"}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	code, out, errs := correr(dir, "leer", srv.URL+"/o/p/archivo/@7/a.go#L2")
	if code != salidaBien || strings.TrimSpace(out) != "dos" || !strings.Contains(errs, avisoDeEnlace) {
		t.Errorf("leer: %d %q %q", code, out, errs)
	}
	if pedido != "/api/v1/projects/o/p/file?path=a.go&ref=7" {
		t.Errorf("pidió %q", pedido)
	}
	// Con el proyecto y la ruta, sin enlace, también lee el archivo.
	code, out, errs = correr(dir, "leer", "o/p", "a.go", "--cambio", "@7")
	if code != salidaBien || !strings.Contains(out, "tres") || pedido != "/api/v1/projects/o/p/file?path=a.go&ref=7" {
		t.Errorf("leer proyecto y ruta: %d %q %q %q", code, out, errs, pedido)
	}
	pedido = ""
	if code, _, errs := correr(dir, "leer", "https://otro.example.com/o/p/archivo/@7/a.go"); code != salidaUso || pedido != "" {
		t.Errorf("otro servidor: %d %q %q", code, errs, pedido)
	}
}
