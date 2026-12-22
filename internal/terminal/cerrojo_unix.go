//go:build unix

package terminal

import (
	"os"
	"path/filepath"
	"syscall"
)

// cerrojo deja que un solo proceso a la vez refresque o cambie la sesión: el token de refresco es de un solo uso y usarlo
// dos veces cierra la sesión entera. Se suelta solo si el proceso muere.
func (a almacen) cerrojo() (func(), error) {
	if err := a.preparar(); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(a.dir, "cerrojo"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fallo(salidaOtro, "No se pudo abrir el cerrojo en "+a.dir+".")
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		return nil, fallo(salidaOtro, "No se pudo tomar el cerrojo en "+a.dir+".")
	}
	return func() { f.Close() }, nil
}
