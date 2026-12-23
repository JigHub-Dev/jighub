package terminal

// Lo que se guarda: una sesión en un archivo 600 dentro de una carpeta 700. El servidor va dentro, junto al token, y es el
// único al que se le manda.

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"jighub/internal/terminalid"
)

const (
	claseDispositivo = "dispositivo" // entró una persona con el código: el token se refresca
	claseToken       = "token"       // un token jh_agt_ o jh_pat_ que llegó por la entrada estándar

	maxSesion = 64 << 10
)

type sesion struct {
	Servidor string    `json:"servidor"`
	Clase    string    `json:"clase"`
	Token    string    `json:"token"`
	Refresco string    `json:"refresco,omitempty"`
	Vence    time.Time `json:"vence,omitzero"`
	Clave    []byte    `json:"clave,omitempty"` // semilla Ed25519 de esta máquina (DPoP)
}

// almacen es la carpeta de la sesión.
type almacen struct{ dir string }

// variableConfig cambia la carpeta donde se guarda la sesión (otra identidad, o una prueba).
var variableConfig = strings.ToUpper(terminalid.Nombre) + "_CONFIG"

func nuevoAlmacen(getenv func(string) string) (almacen, error) {
	if dir := getenv(variableConfig); dir != "" {
		return almacen{dir}, nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return almacen{}, fallo(salidaOtro, "No se sabe dónde guardar la sesión: define "+variableConfig+".")
	}
	return almacen{filepath.Join(base, terminalid.Nombre)}, nil
}

func (a almacen) archivo() string { return filepath.Join(a.dir, "sesion.json") }

// privado rechaza lo que otros pueden leer o abrir. En Windows los permisos de Unix no dicen nada.
func privado(info fs.FileInfo, ruta, modo string) error {
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return fallo(salidaSesion, ruta+" lo pueden abrir otras cuentas de esta máquina. Ciérralo con chmod "+modo+" y vuelve a entrar.")
	}
	return nil
}

var errSinSesion = fallo(salidaSesion, "No has entrado. Usa: "+terminalid.Nombre+" entrar <dirección> (sin nadie delante: "+variableToken+" y "+variableServidor+" en el entorno)")

// leer devuelve la sesión guardada o errSinSesion.
func (a almacen) leer() (sesion, error) {
	var s sesion
	dir, err := os.Stat(a.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return s, errSinSesion
	} else if err != nil {
		return s, fallo(salidaSesion, "No se pudo abrir "+a.dir+".")
	}
	if err := privado(dir, a.dir, "700"); err != nil {
		return s, err
	}
	info, err := os.Lstat(a.archivo())
	if errors.Is(err, fs.ErrNotExist) {
		// El archivo solo existe cuando el llavero falló, así que si está manda él; si no, se mira el llavero.
		return a.leerDelLlavero()
	} else if err != nil || !info.Mode().IsRegular() {
		return s, fallo(salidaSesion, a.archivo()+" no es un archivo corriente: bórralo y vuelve a entrar.")
	}
	if err := privado(info, a.archivo(), "600"); err != nil {
		return s, err
	}
	f, err := os.Open(a.archivo())
	if err != nil {
		return s, fallo(salidaSesion, "No se pudo leer "+a.archivo()+".")
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxSesion))
	rota := a.archivo() + " está roto: bórralo y vuelve a entrar."
	if err != nil {
		return s, fallo(salidaSesion, rota)
	}
	return decodificar(raw, rota)
}

// decodificar lee una sesión guardada; rota es lo que se dice si no vale.
func decodificar(raw []byte, rota string) (sesion, error) {
	var s sesion
	if json.Unmarshal(raw, &s) != nil || s.Token == "" {
		return sesion{}, fallo(salidaSesion, rota)
	}
	// Quien edite lo guardado no consigue mandar el token en claro fuera de esta máquina.
	if canonico, err := servidor(s.Servidor); err != nil || canonico != s.Servidor {
		return sesion{}, fallo(salidaSesion, rota)
	}
	return s, nil
}

// preparar crea la carpeta si falta. Una que ya existe y está abierta no se toca: puede ser de otra cosa.
func (a almacen) preparar() error {
	if err := os.MkdirAll(a.dir, 0o700); err != nil {
		return fallo(salidaOtro, "No se pudo crear "+a.dir+".")
	}
	info, err := os.Stat(a.dir)
	if err != nil {
		return fallo(salidaOtro, "No se pudo abrir "+a.dir+".")
	}
	return privado(info, a.dir, "700")
}

// guardar reemplaza la sesión de una vez: nunca queda a medias ni abierta a otros.
func (a almacen) guardar(s sesion) error {
	if err := a.preparar(); err != nil {
		return err
	}
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	if a.enLlavero() {
		// La marca va antes que la entrada: en el llavero no puede quedar nada que no se sepa que está.
		_, habia := a.marca()
		if err := reemplazar(a.rutaMarca(), strings.NewReader(s.Servidor), 0o600); err != nil {
			return fallo(salidaOtro, "No se pudo escribir en "+a.dir+".")
		}
		if a.alLlavero(raw) {
			if err := os.Remove(a.archivo()); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return fallo(salidaOtro, "La sesión está en el llavero, pero no se pudo borrar "+a.archivo()+": bórralo a mano.")
			}
			return nil
		}
		if !habia {
			_ = os.Remove(a.rutaMarca())
		}
	}
	f, err := os.CreateTemp(a.dir, ".sesion-*") // nace 600
	if err != nil {
		return fallo(salidaOtro, "No se pudo escribir en "+a.dir+".")
	}
	defer os.Remove(f.Name()) // sin efecto si ya se renombró
	_, err = f.Write(raw)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), a.archivo())
	}
	if err != nil {
		return fallo(salidaOtro, "No se pudo guardar la sesión en "+a.dir+".")
	}
	return nil
}

func (a almacen) borrar() error {
	if err := os.Remove(a.archivo()); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fallo(salidaOtro, "No se pudo borrar "+a.archivo()+": bórralo a mano.")
	}
	base, hay := a.marca()
	if !hay {
		return nil
	}
	if !a.fueraDelLlavero() {
		return fallo(salidaOtro, "La sesión de "+base+" sigue en el llavero del sistema: no se pudo borrar. Desbloquéalo y repite «"+
			terminalid.Nombre+" salir», o borra a mano la entrada «"+terminalid.Nombre+"».")
	}
	if err := os.Remove(a.rutaMarca()); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fallo(salidaOtro, "No se pudo borrar "+a.rutaMarca()+": bórralo a mano.")
	}
	return nil
}
