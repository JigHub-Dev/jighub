package terminal

// La sesión va al llavero del sistema: Llavero en macOS (`security`), Secret Service en Linux (`secret-tool`) y el
// Administrador de credenciales en Windows (llavero_windows.go). El archivo
// de siempre queda para cuando no hay llavero o no responde. El secreto nunca viaja como argumento de un proceso: a
// `security -i` se le dicta por la entrada y `secret-tool store` lo lee de ella.
//
// Solo lo usa la carpeta de sesión de fábrica: con JH_CONFIG cada identidad guarda su archivo en la suya.
//
// Cuando algo va al llavero queda una marca en la carpeta, con la dirección del servidor (no es secreta). Sin marca no se
// pregunta al llavero. Con ella, que no conteste no es lo mismo que no haber entrado: bloqueado o sin D-Bus, `secret-tool`
// contesta a «lookup» y a «clear» como si no hubiera nada.

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"jighub/internal/terminalid"
)

const marcaLlavero = "en-llavero"

var llaveroPlazo = 30 * time.Second // abrir el llavero puede pedirle algo a la persona; variable para las pruebas

var errLlaveroMudo = errors.New("el llavero no contesta")

// llaveroSinPrograma es un llavero al que se llama directamente: el Administrador de credenciales de Windows.
type llaveroSinPrograma interface {
	leer(nombre string) ([]byte, error) // errSinEntrada solo si seguro que no está
	escribir(nombre, cuenta string, secreto []byte) error
	borrar(nombre string) error
}

var llaveroNativo llaveroSinPrograma // nil: se usa `security` o `secret-tool`

// nombreNativo es el de la entrada en el Administrador de credenciales.
func (a almacen) nombreNativo() string { return terminalid.Nombre + "/" + a.cuenta() }

func (a almacen) rutaMarca() string { return filepath.Join(a.dir, marcaLlavero) }

// marca dice si en el llavero hay, o puede quedar, una sesión de esta carpeta, y de qué servidor.
func (a almacen) marca() (string, bool) {
	raw, err := os.ReadFile(a.rutaMarca())
	if errors.Is(err, fs.ErrNotExist) {
		return "", false
	}
	base, err := servidor(string(raw))
	if err != nil {
		return "", true
	}
	return base, true
}

func (a almacen) enLlavero() bool {
	base, err := os.UserConfigDir()
	return err == nil && filepath.Dir(a.dir) == filepath.Join(base, terminalid.Nombre, carpetaServidores)
}

// cuenta es la del llavero: una por servidor.
func (a almacen) cuenta() string { return "sesion-" + filepath.Base(a.dir) }

func llaveroCorre(entrada, programa string, args ...string) (string, error) {
	ctx, cancelar := context.WithTimeout(context.Background(), llaveroPlazo)
	defer cancelar()
	c := exec.CommandContext(ctx, programa, args...)
	c.Stdin = strings.NewReader(entrada)
	var salida bytes.Buffer
	c.Stdout = &salida
	// Matar el programa no basta: un proceso suyo (un envoltorio, un D-Bus que arranca) puede quedarse con la salida abierta.
	c.WaitDelay = time.Second
	err := c.Run()
	switch {
	case ctx.Err() != nil:
		err = errLlaveroMudo
	case errors.Is(err, exec.ErrWaitDelay): // acabó bien; solo quedó la salida abierta
		err = nil
	}
	return strings.TrimSpace(salida.String()), err
}

// llaveroOrden da el programa y los argumentos de cada operación («leer», «borrar», «buscar»); «» si aquí no hay llavero.
func llaveroOrden(operacion, cuenta string) (string, []string) {
	servicio := terminalid.Nombre
	switch runtime.GOOS {
	case "darwin":
		args := []string{"find-generic-password", "-s", servicio, "-a", cuenta}
		switch operacion {
		case "leer":
			args = append(args, "-w")
		case "borrar":
			args[0] = "delete-generic-password"
		}
		return "/usr/bin/security", args
	case "linux":
		programa, err := exec.LookPath("secret-tool")
		if err != nil {
			return "", nil
		}
		verbo := map[string]string{"leer": "lookup", "borrar": "clear", "buscar": "search"}[operacion]
		return programa, []string{verbo, "service", servicio, "account", cuenta}
	}
	return "", nil
}

var errSinEntrada = errors.New("el llavero no dio la sesión")

// delLlavero devuelve la sesión guardada en el llavero.
func (a almacen) delLlavero() ([]byte, error) {
	if llaveroNativo != nil {
		if !a.enLlavero() {
			return nil, errSinEntrada
		}
		return llaveroNativo.leer(a.nombreNativo())
	}
	programa, args := llaveroOrden("leer", a.cuenta())
	if programa == "" || !a.enLlavero() {
		return nil, errSinEntrada
	}
	texto, err := llaveroCorre("", programa, args...)
	if err != nil {
		return nil, err
	}
	if texto == "" {
		return nil, errSinEntrada
	}
	return base64.StdEncoding.DecodeString(texto)
}

// vacioEnLlavero dice si allí seguro que no queda la entrada; ante la duda, no. Lo que `secret-tool search` enseña de ella
// se tira sin imprimirlo.
func (a almacen) vacioEnLlavero() bool {
	if llaveroNativo != nil {
		_, err := llaveroNativo.leer(a.nombreNativo())
		return errors.Is(err, errSinEntrada)
	}
	programa, args := llaveroOrden("buscar", a.cuenta())
	if programa == "" {
		return false
	}
	salida, err := llaveroCorre("", programa, args...)
	if runtime.GOOS == "darwin" {
		var salio *exec.ExitError
		return errors.As(err, &salio) && salio.ExitCode() == 44 // errSecItemNotFound
	}
	return err == nil && salida == ""
}

// leerDelLlavero es leer cuando no hay archivo.
func (a almacen) leerDelLlavero() (sesion, error) {
	base, hay := a.marca()
	if !hay {
		return sesion{}, errSinSesion
	}
	raw, err := a.delLlavero()
	if err == nil {
		return decodificar(raw, "La sesión del llavero está rota: usa "+terminalid.Nombre+" salir y vuelve a entrar.")
	}
	if !errors.Is(err, errLlaveroMudo) && a.vacioEnLlavero() { // la borraron a mano
		return sesion{}, errSinSesion
	}
	return sesion{Servidor: base}, fallo(salidaSesion, "La sesión de "+base+" está en el llavero del sistema y ahora no se puede leer. Desbloquéalo y repite la orden, o vuelve a entrar.")
}

// hayLlaveroMac dice si esta carpeta personal tiene llavero. Sin él (un servidor, un agente con otro HOME), pedirle a
// `security` que guarde abre una ventana en la pantalla que ofrece restablecer los llaveros: no se le llama.
func hayLlaveroMac() bool {
	casa, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	for _, nombre := range []string{"login.keychain-db", "login.keychain"} {
		if _, err := os.Stat(filepath.Join(casa, "Library", "Keychains", nombre)); err == nil {
			return true
		}
	}
	return false
}

// alLlavero guarda y comprueba que se puede volver a leer: `security -i` no dice por su salida si algo falló.
func (a almacen) alLlavero(raw []byte) bool {
	if !a.enLlavero() {
		return false
	}
	if llaveroNativo != nil {
		if llaveroNativo.escribir(a.nombreNativo(), a.cuenta(), raw) != nil {
			return false
		}
		hay, err := a.delLlavero()
		return err == nil && bytes.Equal(hay, raw)
	}
	secreto := base64.StdEncoding.EncodeToString(raw)
	var err error
	switch runtime.GOOS {
	case "darwin":
		if !hayLlaveroMac() {
			return false
		}
		orden := "add-generic-password -U -s " + terminalid.Nombre + " -a " + a.cuenta() + " -w " + secreto + "\n"
		_, err = llaveroCorre(orden, "/usr/bin/security", "-i")
	case "linux":
		programa, falta := exec.LookPath("secret-tool")
		if falta != nil {
			return false
		}
		_, err = llaveroCorre(secreto, programa, "store", "--label="+terminalid.Nombre, "service", terminalid.Nombre, "account", a.cuenta())
	default:
		return false
	}
	if err != nil {
		return false
	}
	hay, err := a.delLlavero()
	return err == nil && bytes.Equal(hay, raw)
}

// fueraDelLlavero borra la entrada; false si no se puede asegurar que ya no esté.
func (a almacen) fueraDelLlavero() bool {
	if llaveroNativo != nil {
		_ = llaveroNativo.borrar(a.nombreNativo())
	} else if programa, args := llaveroOrden("borrar", a.cuenta()); programa != "" {
		_, _ = llaveroCorre("", programa, args...)
	}
	return a.vacioEnLlavero()
}

// avisarSinLlavero dice, al entrar, que la sesión quedó en un archivo porque el llavero no la aceptó.
func (p *peticion) avisarSinLlavero(alm almacen) {
	if !alm.enLlavero() {
		return
	}
	if _, err := os.Lstat(alm.archivo()); err != nil {
		return
	}
	porque := p.tr("en Linux hacen falta secret-tool y un llavero abierto")
	if runtime.GOOS == "darwin" {
		porque = p.tr("este usuario no tiene un llavero abierto en esta máquina")
	}
	if llaveroNativo != nil {
		porque = p.tr("en una sesión por red, como SSH, Windows no deja usar el Administrador de credenciales")
	}
	fmt.Fprintf(p.err, p.tr("Aviso: no se pudo usar el llavero del sistema (%s). La sesión queda en %s, que solo puede leer tu cuenta.\n"),
		porque, alm.archivo())
	if _, queda := alm.marca(); queda {
		fmt.Fprintf(p.err, p.tr("En el llavero queda la sesión anterior: se borra con «%s salir» cuando responda.\n"), terminalid.Nombre)
	}
}
