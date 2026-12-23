package terminal

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"jighub/internal/terminalid"
)

// credencialesFalsas hace de Administrador de credenciales: «roto» es una sesión de Windows por red, donde nada contesta.
type credencialesFalsas struct {
	entradas map[string][]byte
	roto     bool
}

var errSinSesionDeRed = errors.New("no hay sesión de inicio")

func (c *credencialesFalsas) leer(nombre string) ([]byte, error) {
	if c.roto {
		return nil, errSinSesionDeRed
	}
	if v, hay := c.entradas[nombre]; hay {
		return bytes.Clone(v), nil
	}
	return nil, errSinEntrada
}

func (c *credencialesFalsas) escribir(nombre, _ string, secreto []byte) error {
	if c.roto {
		return errSinSesionDeRed
	}
	c.entradas[nombre] = bytes.Clone(secreto)
	return nil
}

func (c *credencialesFalsas) borrar(nombre string) error {
	if c.roto {
		return errSinSesionDeRed
	}
	delete(c.entradas, nombre)
	return nil
}

func nuevoNativo(t *testing.T) (*llaveroFalso, *credencialesFalsas) {
	t.Helper()
	base := t.TempDir()
	// La carpeta de fábrica, en cada sistema.
	t.Setenv("HOME", filepath.Join(base, "casa"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(base, "config"))
	t.Setenv("AppData", filepath.Join(base, "config"))
	config, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	c := &credencialesFalsas{entradas: map[string][]byte{}}
	antes := llaveroNativo
	llaveroNativo = c
	t.Cleanup(func() { llaveroNativo = antes })
	return &llaveroFalso{t: t, raiz: almacen{filepath.Join(config, terminalid.Nombre)}, fuera: t.TempDir()}, c
}

func TestLlaveroNativoGuardaYSalirNoDaPorBorradoLoQueNoVe(t *testing.T) {
	l, c := nuevoNativo(t)
	a := nuevoEspia(t, "a")
	l.entrar(a, a.token)
	if l.enArchivo(a) || len(c.entradas) != 1 {
		t.Fatal("la sesión no quedó solo en el llavero")
	}
	c.roto = true
	l.correr(salidaSesion, "no se puede leer", "quien")
	l.correr(salidaOtro, "sigue en el llavero", "salir")
	nada(t, "llavero sin contestar", a)
	c.roto = false
	l.correr(0, "Se borró el token", "salir")
	if len(c.entradas) != 0 {
		t.Error("salir dejó la entrada")
	}
	l.correr(0, "No había ninguna sesión", "salir")
}

func TestSinLlaveroNativoLaSesionVaAUnArchivo(t *testing.T) {
	l, c := nuevoNativo(t)
	a := nuevoEspia(t, "a")
	c.roto = true
	l.entrar(a, a.token)
	if !l.enArchivo(a) {
		t.Fatal("tenía que quedar en un archivo")
	}
	l.correr(0, "Se borró el token", "salir")
	l.correr(0, "No había ninguna sesión", "salir")
}
