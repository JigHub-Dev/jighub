package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDescargaCortadaLoDice(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/export"):
			w.Header().Set("X-Truncated", "true")
			w.Header().Set("X-Total-Rows", "100000")
		case strings.HasSuffix(r.URL.Path, "/stats"):
			w.Header().Set("X-Jighub-Truncado", "true")
		default:
			w.Header().Set("X-Truncated", "false")
		}
		_, _ = io.WriteString(w, "a,b\n1,2\n")
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	for _, c := range []struct {
		args  []string
		aviso string
	}{
		{[]string{"auditoria", "exportar", "o", "--csv"}, "Hay más: solo salen 100000 filas. "},
		{[]string{"estadisticas", "csv", "o/p"}, "Hay más: el archivo está cortado. Pide menos días con --dias 7."},
		{[]string{"accesos", "proyecto", "o/p", "--csv"}, ""},
	} {
		codigo, sale, errores := correr(dir, c.args...)
		if codigo != 0 || sale != "a,b\n1,2\n" {
			t.Errorf("%v: %d %q %q", c.args, codigo, sale, errores)
		}
		if c.aviso == "" && strings.Contains(errores, "Hay más") || !strings.Contains(errores, c.aviso) {
			t.Errorf("%v: aviso %q", c.args, errores)
		}
	}
}

func TestListasPaginadasAceptanElCursorQueEnsenan(t *testing.T) {
	var pedido string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pedido = r.URL.RequestURI()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":[],"next_cursor":"c2"}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	for _, c := range []struct {
		args []string
		pide string
	}{
		{[]string{"proyecto", "exportaciones", "o/p", "--cursor", "c1"}, "/api/v1/projects/o/p/exports?cursor=c1"},
		{[]string{"proyecto", "derivados", "o/p", "--cursor", "c1"}, "/api/v1/projects/o/p/forks?cursor=c1"},
		{[]string{"tablero", "informes", "o", "1", "--cursor", "c1"}, "/api/v1/orgs/o/boards/1/status-updates?cursor=c1"},
		{[]string{"propiedad", "buscar", "o", "k=v", "--cursor", "c1"}, "/api/v1/orgs/o/projects?cursor=c1&property=k%3Av"},
		{[]string{"discusion", "categorias", "o/p", "--cursor", "c1", "--limite", "5"}, "/api/v1/projects/o/p/discussion-categories?cursor=c1&limit=5"},
	} {
		codigo, sale, errores := correr(dir, c.args...)
		if codigo != 0 || pedido != c.pide || !strings.Contains(sale, "Hay más: --cursor c2") {
			t.Errorf("%v: %d %q %q %q", c.args, codigo, pedido, sale, errores)
		}
	}
}

func TestListasConTopeFijoDicenQueHayMas(t *testing.T) {
	var pedido string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pedido = r.URL.RequestURI()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/removed"):
			_, _ = io.WriteString(w, `{"data":[{"id":"e1","kind":"label","name":"vieja"}],"truncated":true}`)
		case strings.HasSuffix(r.URL.Path, "/unseen"):
			_, _ = io.WriteString(w, `{"conversations":[{"kind":"issue","number":1,"new_comments":2}],"truncated":true}`)
		case strings.HasSuffix(r.URL.Path, "/jobs"):
			_, _ = io.WriteString(w, `{"queues":[],"discarded":[{"id":1,"kind":"k"}],"truncated":true}`)
		case strings.Contains(r.URL.Path, "/trunks/"):
			_, _ = io.WriteString(w, `{"trunk":{"name":"v1"},"changes":[{"tx":40}],"truncated":true}`)
		case strings.HasSuffix(r.URL.Path, "/former-names"):
			_, _ = io.WriteString(w, `{"names":[{"tx":9,"from":"b.go"},{"tx":5,"from":"a.go"}],"truncated":true}`)
		default:
			_, _ = io.WriteString(w, `{"days":30,"files":[{"path":"a.go","changes":2}],"truncated":true}`)
		}
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	for _, c := range []struct {
		args   []string
		quiero string
	}{
		{[]string{"organizacion", "quitado", "o"}, "Hay más: salen las 500 más recientes"},
		{[]string{"novedades", "lista", "o/p"}, "Hay más: salen 1 (el tope)."},
		{[]string{"instalacion", "trabajos"}, "Hay más descartados: salen los 1 últimos. Con --tipo T"},
		{[]string{"tronco", "ver", "o/p", "v1"}, "cambios o/p --tronco v1"},
		{[]string{"archivo", "nombres", "o/p", "c.go"}, "archivo nombres o/p a.go --cambio @4"},
		{[]string{"mas-cambiados", "o/p"}, "Hay más: salen los 1 que más cambian. Con --limite N ves hasta 100."},
	} {
		codigo, sale, errores := correr(dir, c.args...)
		if codigo != 0 || !strings.Contains(sale, c.quiero) {
			t.Errorf("%v: %d %q %q", c.args, codigo, sale, errores)
		}
	}
	if codigo, _, errores := correr(dir, "archivo", "nombres", "o/p", "a.go", "--cambio", "@4"); codigo != 0 || pedido != "/api/v1/projects/o/p/former-names?path=a.go&ref=4" {
		t.Errorf("con --cambio: %d %q %q", codigo, pedido, errores)
	}
}

func TestOrdenesLeenLaMarcaDeQueHayMas(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/size"):
			_, _ = io.WriteString(w, `{"tx":9,"entries_total":4,"entries":[{"path":"a.go","kind":"file"}]}`)
		case strings.HasSuffix(r.URL.Path, "/cuts"):
			_, _ = io.WriteString(w, `{"available":true,"total":60,"cuts":[{"id":"c1","state":"open"}]}`)
		case strings.HasSuffix(r.URL.Path, "/forks"):
			_, _ = io.WriteString(w, `{"total":1,"data":[{"project":"x/y"}],"truncated":true}`)
		default:
			_, _ = io.WriteString(w, `{"looked":100,"matched":7,"changes":[{"tx":3,"agent":"robot","files":["a.sql"],"total":6}]}`)
		}
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	for _, c := range []struct {
		args   []string
		quiero []string
	}{
		{[]string{"peso", "o/p"}, []string{"Hay más: 3 que pesan menos."}},
		{[]string{"tropiezos", "o/p"}, []string{"Hay más: 59 grupos sin listar."}},
		{[]string{"proyecto", "derivados", "o/p"}, []string{"Hay más: salen los 1 más nuevos (el tope)."}},
		{[]string{"proyecto", "simular-zona", "o/p", "**/*.sql"}, []string{"a.sql y 5 más", "Hay más: se listan los 1 más nuevos de 7."}},
	} {
		codigo, sale, errores := correr(dir, c.args...)
		for _, quiero := range c.quiero {
			if codigo != 0 || !strings.Contains(sale, quiero) {
				t.Errorf("%v: falta %q: %d %q %q", c.args, quiero, codigo, sale, errores)
			}
		}
	}
}
