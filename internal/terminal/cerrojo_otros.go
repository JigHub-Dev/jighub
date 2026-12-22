//go:build !unix

package terminal

import (
	"os"
	"path/filepath"
	"time"
)

// cerrojo, sin flock: un archivo que solo uno puede crear. Uno de hace más de dos minutos es de un proceso que murió.
func (a almacen) cerrojo() (func(), error) {
	if err := a.preparar(); err != nil {
		return nil, err
	}
	ruta := filepath.Join(a.dir, "cerrojo")
	for fin := time.Now().Add(plazo); time.Now().Before(fin); time.Sleep(200 * time.Millisecond) {
		f, err := os.OpenFile(ruta, os.O_CREATE|os.O_EXCL, 0o600)
		if err == nil {
			f.Close()
			return func() { _ = os.Remove(ruta) }, nil
		}
		if info, err := os.Stat(ruta); err == nil && time.Since(info.ModTime()) > 2*time.Minute {
			_ = os.Remove(ruta)
		}
	}
	return nil, fallo(salidaOtro, "Otro proceso tiene el cerrojo en "+a.dir+".")
}
