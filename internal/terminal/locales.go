package terminal

// Lo que sale de esta máquina hacia el servidor (un informe, los archivos de `escribir`). Quien lo nombra suele ser un guion de
// CI dentro de un código que no escribió: un enlace plantado ahí no puede sacar otro archivo sin que se note. Dentro de la
// carpeta de trabajo, ningún enlace (tampoco el de una carpeta intermedia) lleva fuera de ella; y el archivo nombrado no puede
// ser él mismo un enlace, esté donde esté.

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// leerParaSubir lee un archivo corriente de hasta `tope` bytes.
func leerParaSubir(ruta string, tope int) ([]byte, fs.FileInfo, error) {
	no := uso("No se sube «" + linea(ruta) + "»: tiene que ser un archivo corriente. No se sigue un enlace, ni una carpeta enlazada que salga de esta.")
	abs, err := filepath.Abs(ruta)
	if err != nil {
		return nil, nil, no
	}
	mirar, abrirlo, nombre := os.Lstat, os.Open, abs
	if aqui, err := os.Getwd(); err == nil {
		if rel, err := filepath.Rel(aqui, abs); err == nil && filepath.IsLocal(rel) {
			raiz, err := os.OpenRoot(aqui)
			if err != nil {
				return nil, nil, no
			}
			defer raiz.Close()
			mirar, abrirlo, nombre = raiz.Lstat, raiz.Open, rel
		}
	}
	antes, err := mirar(nombre)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, uso("No existe «" + linea(ruta) + "» en esta máquina: las rutas se buscan desde la carpeta donde estás.")
	}
	if err != nil || !antes.Mode().IsRegular() {
		return nil, nil, no
	}
	grande := uso(fmt.Sprintf("«%s» pesa más de lo que se puede enviar (%d MiB).", linea(ruta), max(tope>>20, 1)))
	if antes.Size() > int64(tope) {
		return nil, nil, grande
	}
	f, err := abrirlo(nombre)
	if err != nil {
		return nil, nil, no
	}
	defer f.Close()
	// Que sea el mismo que se miró: entre una cosa y otra pudo cambiarse por un enlace.
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || !os.SameFile(antes, info) {
		return nil, nil, no
	}
	datos, err := io.ReadAll(io.LimitReader(f, int64(tope)+1))
	if err != nil {
		return nil, nil, fallo(salidaOtro, "No se pudo leer «"+linea(ruta)+"».")
	}
	if len(datos) > tope {
		return nil, nil, grande
	}
	return datos, info, nil
}
