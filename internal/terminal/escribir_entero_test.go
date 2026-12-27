//go:build unix

package terminal

import (
	"errors"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"testing"
)

// Un archivo que no se escribe entero (disco lleno) no se queda: pasaría por bueno y estorbaría al repetir la orden.
func TestLoQueNoSeEscribeEnteroNoSeQueda(t *testing.T) {
	const texto = "más de cuatro bytes"
	escrituras := map[string]func(string) error{
		"notas":  func(d string) error { return (&peticion{}).guardarNotas(d, texto) },
		"diff":   func(d string) error { return guardarNuevo(d, texto) },
		"dejado": func(d string) error { return (&peticion{}).guardarDejado(d, []byte(texto)) },
		"pagina": func(d string) error { return escribirPagina(d, texto) },
	}
	dir := t.TempDir()
	previo := filepath.Join(dir, "previo")
	if err := os.WriteFile(previo, []byte("mío"), 0o600); err != nil {
		t.Fatal(err)
	}
	var antes syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &antes); err != nil {
		t.Fatal(err)
	}
	signal.Ignore(syscall.SIGXFSZ) // así el exceso es un error de escritura y no mata la prueba
	defer signal.Reset(syscall.SIGXFSZ)
	tope := antes
	tope.Cur = 4
	if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &tope); err != nil {
		t.Fatal(err)
	}
	fallos := map[string]error{}
	for nombre, escribir := range escrituras {
		fallos[nombre] = escribir(filepath.Join(dir, nombre))
	}
	encima := escribirPagina(previo, texto)
	if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &antes); err != nil {
		t.Fatal(err)
	}
	for nombre, err := range fallos {
		if err == nil {
			t.Errorf("%s: no dijo que falló", nombre)
		}
		if _, err := os.Stat(filepath.Join(dir, nombre)); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s: quedó a medias: %v", nombre, err)
		}
	}
	if b, err := os.ReadFile(previo); encima == nil || err != nil || string(b) != "mío" {
		t.Errorf("lo que ya estaba no se toca: %v %q %v", encima, b, err)
	}
}
