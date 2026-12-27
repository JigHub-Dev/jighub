package terminal

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"jighub/internal/terminalid"
)

// llaveroFalso pone en el PATH un secret-tool de mentira y lleva la carpeta de sesiones de fábrica a una temporal. Se
// porta como el de verdad: «abierto», «bloqueado» (todo parece vacío salvo «search») o «sin-bus».
type llaveroFalso struct {
	t     *testing.T
	dir   string
	raiz  almacen
	fuera string
}

func nuevoLlaveroFalso(t *testing.T) *llaveroFalso {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("secret-tool es el llavero de Linux")
	}
	l := &llaveroFalso{t: t, dir: t.TempDir(), fuera: t.TempDir()}
	entradas := filepath.Join(l.dir, "entradas")
	bin := filepath.Join(l.dir, "bin")
	for _, d := range []string{entradas, bin} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	guion := fmt.Sprintf(`#!/bin/sh
d='%s'
for a; do cuenta=$a; done
f="$d/entradas/$cuenta"
estado=$(cat "$d/estado")
if [ "$estado" = sin-bus ]; then echo "secret-tool: Cannot autolaunch D-Bus without X11" >&2; exit 1; fi
echo "$1" >>"$d/llamadas"
case "$1" in
store) [ "$estado" = abierto ] || exit 1; cat >"$f" ;;
lookup) [ "$estado" = abierto ] && [ -f "$f" ] || exit 1; cat "$f" ;;
clear) [ "$estado" = abierto ] && [ -f "$f" ] || exit 1; rm "$f" ;;
search) if [ -f "$f" ]; then echo "[/1]"; fi ;;
esac
`, l.dir)
	if err := os.WriteFile(filepath.Join(bin, "secret-tool"), []byte(guion), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", filepath.Join(l.dir, "casa"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(l.dir, "config"))
	t.Setenv("PATH", bin+":/usr/bin:/bin")
	l.raiz = almacen{filepath.Join(l.dir, "config", terminalid.Nombre)}
	l.poner("abierto")
	return l
}

func (l *llaveroFalso) poner(estado string) {
	l.t.Helper()
	if err := os.WriteFile(filepath.Join(l.dir, "estado"), []byte(estado), 0o600); err != nil {
		l.t.Fatal(err)
	}
}

func (l *llaveroFalso) entradas() int {
	l.t.Helper()
	hay, err := os.ReadDir(filepath.Join(l.dir, "entradas"))
	if err != nil {
		l.t.Fatal(err)
	}
	return len(hay)
}

func (l *llaveroFalso) entrar(e *espia, token string) {
	l.t.Helper()
	if err := l.raiz.de(e.url).guardar(sesion{Servidor: e.url, Clase: claseToken, Token: token}); err != nil {
		l.t.Fatal(err)
	}
}

func (l *llaveroFalso) enArchivo(e *espia) bool {
	_, err := os.Stat(l.raiz.de(e.url).archivo())
	return err == nil
}

// correr ejecuta una orden con la carpeta de fábrica y exige su código de salida y lo que dice.
func (l *llaveroFalso) correr(codigo int, dice string, args ...string) {
	l.t.Helper()
	code, out, errs := correrEn("", l.fuera, args...)
	if code != codigo || !strings.Contains(out+errs, dice) {
		l.t.Errorf("%v: salida %d, se esperaba %d y «%s»\n%s%s", args, code, codigo, dice, out, errs)
	}
}

// Cada lectura del llavero lanza un programa: una orden lee la sesión una vez, no una por petición.
func TestUnaOrdenLeeElLlaveroUnaVez(t *testing.T) {
	l, a := nuevoLlaveroFalso(t), nuevoEspia(t, "a")
	l.entrar(a, a.token)
	antes := Version
	Version = "1.0.0" // con una versión publicada, al final de la orden se mira también si hay otra
	t.Cleanup(func() { Version = antes })
	llamadas := filepath.Join(l.dir, "llamadas")
	if err := os.WriteFile(llamadas, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	// «api» pide la sesión dos veces: para mirar lo que se envía y para enviarlo.
	l.correr(0, "bot-a", "api", "/api/v1/user")
	hechas, err := os.ReadFile(llamadas)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(hechas), "lookup"); n != 1 {
		t.Errorf("la orden leyó el llavero %d veces:\n%s", n, hechas)
	}
}

func TestSalirNoDaPorBorradoLoQueSigueEnElLlavero(t *testing.T) {
	for _, estado := range []string{"bloqueado", "sin-bus"} {
		t.Run(estado, func(t *testing.T) {
			l, a := nuevoLlaveroFalso(t), nuevoEspia(t, "a")
			l.entrar(a, a.token)
			if l.enArchivo(a) || l.entradas() != 1 {
				t.Fatal("la sesión no quedó solo en el llavero")
			}
			l.poner(estado)
			l.correr(salidaSesion, "no se puede leer", "quien")
			l.correr(salidaOtro, "sigue en el llavero", "salir")
			nada(t, estado, a)
			if l.entradas() != 1 {
				t.Fatal("la entrada tenía que seguir")
			}
			l.poner("abierto")
			l.correr(0, "Se borró el token", "salir")
			if l.entradas() != 0 {
				t.Error("salir dejó la entrada")
			}
			l.correr(0, "No había ninguna sesión", "salir")
		})
	}
}

func TestEntrarSinLlaveroNoDejaVolverLaSesionAnteriorTrasSalir(t *testing.T) {
	l, a, b := nuevoLlaveroFalso(t), nuevoEspia(t, "a"), nuevoEspia(t, "b")
	l.entrar(a, a.token)
	l.poner("sin-bus")
	l.entrar(a, b.token) // la nueva queda en un archivo y la anterior sigue en el llavero
	if !l.enArchivo(a) {
		t.Fatal("sin llavero tenía que quedar en un archivo")
	}
	l.correr(salidaOtro, "sigue en el llavero", "salir")
	if l.enArchivo(a) {
		t.Error("salir dejó el archivo")
	}
	l.poner("abierto")
	l.correr(0, "Se borró el token", "salir")
	l.correr(salidaSesion, "No has entrado", "quien")
	if l.entradas() != 0 {
		t.Error("salir dejó la sesión anterior en el llavero")
	}
	nada(t, "tras salir", a)
}

func TestSinLlaveroSeEntraYSeSaleConUnArchivo(t *testing.T) {
	l, a := nuevoLlaveroFalso(t), nuevoEspia(t, "a")
	l.poner("sin-bus")
	l.entrar(a, a.token)
	if !l.enArchivo(a) {
		t.Fatal("tenía que quedar en un archivo")
	}
	l.correr(0, "Se borró el token", "salir")
	l.correr(0, "No había ninguna sesión", "salir")
}

func TestUnaSesionBorradaAManoDelLlaveroNoEstorba(t *testing.T) {
	l, a := nuevoLlaveroFalso(t), nuevoEspia(t, "a")
	l.entrar(a, a.token)
	if err := os.RemoveAll(filepath.Join(l.dir, "entradas", l.raiz.de(a.url).cuenta())); err != nil {
		t.Fatal(err)
	}
	l.correr(salidaSesion, "No has entrado", "quien")
	l.correr(0, "No había ninguna sesión", "salir")
}

func TestElPlazoDelLlaveroValeAunqueQuedeOtroProceso(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("usa /bin/sh")
	}
	antes := llaveroPlazo
	llaveroPlazo = 500 * time.Millisecond
	t.Cleanup(func() { llaveroPlazo = antes })

	// El programa no contesta y deja un hijo con la salida abierta.
	empieza := time.Now()
	if _, err := llaveroCorre("", "/bin/sh", "-c", "sleep 20; true"); err == nil {
		t.Error("un llavero que no contesta no puede dar por buena la orden")
	}
	if tardo := time.Since(empieza); tardo > 10*time.Second {
		t.Errorf("tardó %s: el plazo no se cumplió", tardo)
	}

	// Contesta y sale bien, pero el hijo sigue: la respuesta vale.
	llaveroPlazo = 10 * time.Second
	empieza = time.Now()
	salida, err := llaveroCorre("", "/bin/sh", "-c", "echo hola; sleep 20 &")
	if err != nil || salida != "hola" {
		t.Errorf("salida %q, %v", salida, err)
	}
	if tardo := time.Since(empieza); tardo > 8*time.Second {
		t.Errorf("tardó %s esperando al hijo", tardo)
	}
}
