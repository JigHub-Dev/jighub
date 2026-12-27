package authz

import (
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// JIGHUB_DISK_FULL_FILE: el servidor crea ese archivo cuando su disco se llena y lo borra cuando baja (deploy/linux). Mientras
// existe no se escribe nada: ni cuentas, proyectos o archivos, ni comentarios, issues o propuestas (web/freno_disco.go para lo
// que llega por HTTP; los trabajos de fondo lo miran). Entrar, leer, descargar, borrar y administrar siguen.

// DiskFullMessage es lo que se le dice a quien pide algo de eso.
const DiskFullMessage = "el servidor tiene el disco casi lleno: por ahora no se puede escribir ni subir nada; sí entrar, mirar y borrar. Vuelve a probar más tarde" // idioma: no, lo que reciben los programas; en la web, textos.OrgCDiscoLleno

// ErrDiskFull es DiskFullMessage como error.
var ErrDiskFull = idioma.NuevoError(textos.OrgCDiscoLleno)

// diskEvery es cada cuánto la tarea de fondo vuelve a mirar el archivo.
const diskEvery = 5 * time.Second

type diskFlag struct {
	path    string
	full    atomic.Bool
	mu      sync.Mutex // de la mirada: failing
	failing bool
	stop    chan struct{}
}

var disk atomic.Pointer[diskFlag]

// look mira el archivo. Solo «no existe» significa que hay sitio: si no se puede saber, frena y lo deja en el registro.
func (d *diskFlag) look() {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := os.Stat(d.path)
	failing := err != nil && !errors.Is(err, fs.ErrNotExist)
	if failing && !d.failing {
		slog.Error("authz: no se pudo mirar el archivo de disco lleno; se frena toda escritura", "archivo", d.path, "error", err)
	}
	d.failing = failing
	d.full.Store(err == nil || failing)
}

func (d *diskFlag) watch() {
	t := time.NewTicker(diskEvery)
	defer t.Stop()
	for {
		select {
		case <-d.stop:
			return
		case <-t.C:
			d.look()
		}
	}
}

// WatchDiskFile pone el archivo que marca el disco lleno; vacío, sin freno. La llama quien arma el servidor. Lo mira ya y, desde
// entonces, una tarea de fondo: quien escribe solo lee un dato en memoria.
func WatchDiskFile(path string) {
	var d *diskFlag
	if path != "" {
		d = &diskFlag{path: path, stop: make(chan struct{})}
		d.look()
		go d.watch()
	}
	if old := disk.Swap(d); old != nil {
		close(old.stop)
	}
}

// DiskFull dice si el disco está marcado como casi lleno.
func DiskFull() bool {
	d := disk.Load()
	return d != nil && d.full.Load()
}
