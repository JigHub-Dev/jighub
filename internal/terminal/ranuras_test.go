package terminal

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// espia es un jighub de mentira que apunta con qué acceso lo llaman.
type espia struct {
	url     string
	token   string
	mu      sync.Mutex
	accesos []string
}

func nuevoEspia(t *testing.T, letra string) *espia {
	t.Helper()
	e := &espia{token: "jh_agt_" + strings.Repeat(letra, 40)}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != rutaVersion {
			cuerpo, _ := io.ReadAll(r.Body)
			e.mu.Lock()
			e.accesos = append(e.accesos, r.Header.Get("Authorization")+" "+r.URL.RawQuery+" "+string(cuerpo))
			e.mu.Unlock()
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"handle":"bot-`+letra+`","kind":"agent"}`)
	}))
	t.Cleanup(srv.Close)
	e.url = srv.URL
	return e
}

// vistas devuelve lo que llegó desde la última vez.
func (e *espia) vistas() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	v := e.accesos
	e.accesos = nil
	return v
}

// solo exige que haya llegado algo y que todo lleve el acceso propio y no el del otro.
func (e *espia) solo(t *testing.T, que string, otro *espia) {
	t.Helper()
	v := e.vistas()
	if len(v) == 0 {
		t.Errorf("%s: no llegó nada a %s", que, e.url)
	}
	for _, x := range v {
		if !strings.Contains(x, "Bearer "+e.token) || strings.Contains(x, otro.token) {
			t.Errorf("%s: acceso equivocado en %s", que, e.url)
		}
	}
}

func nada(t *testing.T, que string, espias ...*espia) {
	t.Helper()
	for _, e := range espias {
		if v := e.vistas(); len(v) != 0 {
			t.Errorf("%s: %s recibió %d peticiones", que, e.url, len(v))
		}
	}
}

func correrEn(cfg, carpeta string, args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := Ejecutar(context.Background(), Entorno{Args: args, Entrada: strings.NewReader(""), EntradaEsTerminal: true, Salida: &out, Errores: &errb,
		Var: func(k string) string {
			if k == variableConfig {
				return cfg
			}
			return ""
		}, Maquina: "prueba", Sistema: "prueba", Dir: carpeta})
	return code, out.String(), errb.String()
}

func conSesiones(t *testing.T, espias ...*espia) string {
	t.Helper()
	cfg := filepath.Join(t.TempDir(), "cfg")
	for _, e := range espias {
		if err := (almacen{cfg}).de(e.url).guardar(sesion{Servidor: e.url, Clase: claseToken, Token: e.token}); err != nil {
			t.Fatal(err)
		}
	}
	return cfg
}

func TestCadaServidorRecibeSoloSuAcceso(t *testing.T) {
	a, b := nuevoEspia(t, "a"), nuevoEspia(t, "b")
	cfg, fuera := conSesiones(t, a, b), t.TempDir()

	for _, x := range []struct{ va, no *espia }{{a, b}, {b, a}} {
		if code, _, errs := correrEn(cfg, fuera, "issues", "o/p", "--servidor", x.va.url); code != 0 {
			t.Fatalf("--servidor: %d %s", code, errs)
		}
		x.va.solo(t, "--servidor", x.no)
		nada(t, "--servidor", x.no)
	}

	code, out, errs := correrEn(cfg, fuera, "quien")
	if code != 0 || !strings.Contains(out, "@bot-a") || !strings.Contains(out, "@bot-b") {
		t.Fatalf("quien: %d %s %s", code, out, errs)
	}
	a.solo(t, "quien", b)
	b.solo(t, "quien", a)

	if code, _, errs := correrEn(cfg, fuera, "issues", "o/p"); code != salidaUso {
		t.Errorf("con dos sesiones y nada que decida: %d %s", code, errs)
	}
	nada(t, "sin elegir", a, b)
}

func TestLaCarpetaDecideElServidor(t *testing.T) {
	a, b := nuevoEspia(t, "a"), nuevoEspia(t, "b")
	cfg, proyecto := conSesiones(t, a, b), t.TempDir()
	dentro := filepath.Join(proyecto, "src")
	if err := os.Mkdir(dentro, 0o700); err != nil {
		t.Fatal(err)
	}
	if code, _, errs := correrEn(cfg, proyecto, "servidor", "usar", b.url); code != 0 {
		t.Fatalf("servidor usar: %d %s", code, errs)
	}
	nada(t, "apuntar la carpeta", a, b)

	if code, _, errs := correrEn(cfg, dentro, "issues", "o/p"); code != 0 {
		t.Fatalf("en la carpeta: %d %s", code, errs)
	}
	b.solo(t, "en la carpeta", a)
	nada(t, "en la carpeta", a)

	if code, _, errs := correrEn(cfg, dentro, "issues", "o/p", "--servidor", a.url); code != 0 {
		t.Fatalf("--servidor manda: %d %s", code, errs)
	}
	a.solo(t, "--servidor manda", b)
	nada(t, "--servidor manda", b)

	if code, _, _ := correrEn(cfg, t.TempDir(), "issues", "o/p"); code != salidaUso {
		t.Errorf("otra carpeta no hereda: %d", code)
	}
	if code, _, errs := correrEn(cfg, proyecto, "servidor", "soltar"); code != 0 {
		t.Fatalf("servidor soltar: %d %s", code, errs)
	}
	if code, _, _ := correrEn(cfg, proyecto, "issues", "o/p"); code != salidaUso {
		t.Errorf("tras soltar: %d", code)
	}
	nada(t, "sin apunte", a, b)
}

func TestSinSesionEnEseServidorNoSeLeMandaLaDeOtro(t *testing.T) {
	a, b := nuevoEspia(t, "a"), nuevoEspia(t, "b")
	cfg, carpeta := conSesiones(t, a), t.TempDir()
	for _, args := range [][]string{{"issues", "o/p", "--servidor", b.url}, {"quien", "--servidor", b.url}, {"servidor", "usar", b.url}} {
		if code, _, errs := correrEn(cfg, carpeta, args...); code != salidaSesion {
			t.Errorf("%v: %d %s", args[:2], code, errs)
		}
		nada(t, strings.Join(args[:2], " "), a, b)
	}
	// La carpeta apunta a un servidor del que ya se salió: no se usa el que queda.
	cfg = conSesiones(t, a, b)
	if code, _, errs := correrEn(cfg, carpeta, "servidor", "usar", b.url); code != 0 {
		t.Fatalf("servidor usar: %d %s", code, errs)
	}
	if code, _, errs := correrEn(cfg, carpeta, "salir"); code != 0 {
		t.Fatalf("salir: %d %s", code, errs)
	}
	nada(t, "salir de un token", a, b)
	if code, _, errs := correrEn(cfg, carpeta, "issues", "o/p"); code != salidaSesion {
		t.Errorf("tras salir: %d %s", code, errs)
	}
	nada(t, "tras salir", a, b)
	if code, _, errs := correrEn(cfg, t.TempDir(), "issues", "o/p"); code != 0 {
		t.Errorf("la otra sesión sigue: %d %s", code, errs)
	}
	a.solo(t, "la que queda", b)
}

func TestUnaSesionPuestaEnLaCarpetaDeOtroNoSirve(t *testing.T) {
	a, b := nuevoEspia(t, "a"), nuevoEspia(t, "b")
	cfg := conSesiones(t, a)
	if err := (almacen{cfg}).de(b.url).guardar(sesion{Servidor: a.url, Clase: claseToken, Token: a.token}); err != nil {
		t.Fatal(err)
	}
	if code, _, errs := correrEn(cfg, t.TempDir(), "issues", "o/p", "--servidor", b.url); code != salidaSesion {
		t.Errorf("sesión cambiada de sitio: %d %s", code, errs)
	}
	nada(t, "sesión cambiada de sitio", a, b)
}
