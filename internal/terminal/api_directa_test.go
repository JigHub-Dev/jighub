package terminal

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestAPIDirectaSoloHablaConElServidorDeLaSesion(t *testing.T) {
	var fuera atomic.Int32
	ajeno := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { fuera.Add(1) }))
	defer ajeno.Close()
	var vistas []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cuerpo, _ := io.ReadAll(r.Body)
		vistas = append(vistas, strings.TrimSpace(r.Method+" "+r.URL.RequestURI()+" "+string(cuerpo)))
		switch r.URL.Path {
		case "/api/v1/salta":
			http.Redirect(w, r, ajeno.URL+"/api/v1/user", http.StatusTemporaryRedirect)
		case "/api/v1/nada":
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":{"code":"not_found","message":"No existe."}}`)
		default:
			w.Header().Set("X-Secreto", "cabecera-que-no-sale")
			_, _ = io.WriteString(w, `{"eco":"`+r.Header.Get("Authorization")+`"}`)
		}
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	archivo := filepath.Join(t.TempDir(), "cuerpo.json")
	if err := os.WriteFile(archivo, []byte(`{"title":"de archivo"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		args  []string
		vista string
	}{
		{[]string{"/projects/o/p/issues?state=open"}, "GET /api/v1/projects/o/p/issues?state=open"},
		{[]string{"/api/v1/user"}, "GET /api/v1/user"},
		{[]string{"/projects/o/p/issues", "--metodo", "post", "--datos", `{"title":"x"}`}, `POST /api/v1/projects/o/p/issues {"title":"x"}`},
		{[]string{"--metodo=PATCH", "/projects/o/p", "--datos-de", archivo}, `PATCH /api/v1/projects/o/p {"title":"de archivo"}`},
		// Parece otra máquina, pero es una ruta de esta.
		{[]string{"/@" + strings.TrimPrefix(ajeno.URL, "http://")}, "GET /api/v1/@" + strings.TrimPrefix(ajeno.URL, "http://")},
	} {
		vistas = nil
		code, out, errs := correr(dir, append([]string{"api"}, c.args...)...)
		if code != salidaBien || len(vistas) != 1 || vistas[0] != c.vista {
			t.Errorf("%v: %d %v %s", c.args, code, vistas, errs)
		}
		if strings.Contains(out+errs, tokenAgente) || strings.Contains(out+errs, "cabecera-que-no-sale") || !strings.Contains(out, `"eco"`) {
			t.Errorf("%v: salida %s %s", c.args, out, errs)
		}
	}

	enlace := filepath.Join(t.TempDir(), "enlace.json")
	if err := os.Symlink(archivo, enlace); err != nil {
		t.Fatal(err)
	}
	vistas = nil
	for _, args := range [][]string{
		{ajeno.URL + "/api/v1/user"},
		{"//" + strings.TrimPrefix(ajeno.URL, "http://") + "/api/v1/user"},
		{"projects/o/p"},
		{"/projects/../../oauth/token"},
		{"/projects/%2e%2e/%2E%2E/oauth/token"},
		{"/projects/o%2f..%2f..%2foauth"},
		{"/projects//o"},
		{`/projects\..\o`},
		{"/user#x"},
		{"/api/v1"},
		{"/user?t=" + tokenAgente},
		{"/user", "--metodo", "TRACE"},
		{"/user", "--datos", `{}`},
		{"/user", "--metodo", "POST", "--datos", "no es json"},
		{"/user", "--metodo", "POST", "--datos", `{"body":"` + tokenAgente + `"}`},
		{"/user", "--metodo", "POST", "--datos-de", enlace},
		{"/user", "--metodo", "POST", "--datos", `{}`, "--datos-de", archivo},
	} {
		if code, out, errs := correr(dir, append([]string{"api"}, args...)...); code != salidaUso {
			t.Errorf("%v: %d %s %s", args, code, out, errs)
		}
	}
	if len(vistas) != 0 {
		t.Errorf("salieron peticiones: %v", vistas)
	}

	if code, _, errs := correr(dir, "api", "/salta"); code != salidaServidor {
		t.Errorf("redirección: %d %s", code, errs)
	}
	if code, _, errs := correr(dir, "api", "/nada", "--json"); code != salidaNoExiste || !strings.Contains(errs, `"not_found"`) {
		t.Errorf("no existe: %d %s", code, errs)
	}
	if n := fuera.Load(); n != 0 {
		t.Errorf("el otro servidor recibió %d peticiones", n)
	}
}

func TestAPIDirectaPaginaYEsperaAnteEl429(t *testing.T) {
	var vistas []string
	limitado := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vistas = append(vistas, r.URL.RequestURI())
		switch r.URL.Query().Get("cursor") {
		case "":
			_, _ = io.WriteString(w, `{"data":[1,2],"next_cursor":"b","total":4}`)
		case "b":
			if !limitado {
				limitado = true
				w.Header().Set("Retry-After", "7")
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			_, _ = io.WriteString(w, `{"data":[],"next_cursor":"c"}`) // vacía, pero hay más
		case "c":
			_, _ = io.WriteString(w, `{"data":[3,4],"next_cursor":null}`)
		}
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	var esperas []time.Duration
	paginar := func(args ...string) (int, []int, any, string) {
		vistas, limitado, esperas = nil, false, nil
		var out, errs bytes.Buffer
		code := Ejecutar(context.Background(), Entorno{Args: append([]string{"api", "/x", "--paginar"}, args...), Entrada: strings.NewReader(""), Salida: &out, Errores: &errs,
			Var: func(k string) string {
				if k == variableConfig {
					return dir
				}
				return ""
			}, Maquina: "prueba", Sistema: "prueba",
			Dormir: func(_ context.Context, d time.Duration) error { esperas = append(esperas, d); return nil }})
		var got struct {
			Data       []int `json:"data"`
			NextCursor any   `json:"next_cursor"`
		}
		if err := json.Unmarshal(out.Bytes(), &got); err != nil {
			t.Fatalf("%v: %s %s", err, out.String(), errs.String())
		}
		return code, got.Data, got.NextCursor, errs.String()
	}
	code, data, next, errs := paginar()
	if code != salidaBien || len(data) != 4 || next != nil || len(vistas) != 4 || len(esperas) != 1 || esperas[0] != 7*time.Second {
		t.Errorf("entera: %d %v %v %v %v %s", code, data, next, vistas, esperas, errs)
	}
	code, data, next, errs = paginar("--max-paginas", "1")
	if code != salidaBien || len(data) != 2 || next != "b" || !strings.Contains(errs, "cursor=b") {
		t.Errorf("tope de páginas: %d %v %v %s", code, data, next, errs)
	}
}

func TestAPIDirectaMandaLaClaveDeIdempotencia(t *testing.T) {
	var claves []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		claves = append(claves, r.Header.Get("Idempotency-Key"))
		w.Header().Set("Idempotency-Replayed", "true")
		_, _ = io.WriteString(w, `{"number":3}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	code, _, errs := correr(dir, "api", "/x", "--metodo", "POST", "--datos", `{}`, "--clave-idempotencia", "k-1")
	if code != salidaBien || len(claves) != 1 || claves[0] != "k-1" || !strings.Contains(errs, "Respuesta repetida") {
		t.Errorf("con clave: %d %v %s", code, claves, errs)
	}
	for _, args := range [][]string{
		{"/x", "--clave-idempotencia", "k"},
		{"/x", "--metodo", "POST", "--clave-idempotencia", "con espacios"},
		{"/x", "--metodo", "POST", "--clave-idempotencia", tokenAgente},
		{"/x", "--metodo", "POST", "--paginar"},
		{"/x", "--max-paginas", "3"},
		{"/x", "--paginar", "--max-paginas", "0"},
	} {
		if code, _, errs := correr(dir, append([]string{"api"}, args...)...); code != salidaUso {
			t.Errorf("%v: %d %s", args, code, errs)
		}
	}
	if len(claves) != 1 {
		t.Errorf("salieron peticiones: %v", claves)
	}
}
