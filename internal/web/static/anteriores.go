package static

import (
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Estáticos de versiones anteriores. Las pestañas abiertas antes de actualizar siguen pidiendo los archivos con hash de la
// versión con la que se cargaron, y el binario nuevo no los lleva dentro. La propia instalación los conserva: cada versión deja
// al arrancar sus archivos con hash en una carpeta de datos y sirve desde ella los que ya no trae.

// guardar es cuánto se conserva un archivo que la versión en marcha ya no trae.
const guardar = 30 * 24 * time.Hour

// conHashRe son los nombres que genera web/build.mjs (y sus copias precomprimidas): nunca cambian de contenido.
var conHashRe = regexp.MustCompile(`^[a-z0-9-]+-([A-Z2-7]{8}|[0-9a-f]{8})\.(js|css|svg|woff2|webp)(\.br|\.gz)?$`)

// Conservar deja en dir los archivos con hash de esta versión, borra los de versiones que dejaron de usarse hace más de un mes y
// devuelve el manejador de /static/ que sirve también los guardados.
func Conservar(dir string) (http.Handler, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	propios, err := copiar(dir)
	if err != nil {
		return nil, err
	}
	entradas, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, e := range entradas {
		if info, err := e.Info(); err == nil && !propios[e.Name()] && time.Since(info.ModTime()) > guardar {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
	return servir(conAnteriores{dist, os.DirFS(dir)}), nil
}

// copiar escribe en dir lo que falte de esta versión y renueva la fecha de lo que ya estaba: el mes cuenta desde que la última
// versión que lo usaba dejó de arrancar.
func copiar(dir string) (map[string]bool, error) {
	entradas, err := fs.ReadDir(dist, ".")
	if err != nil {
		return nil, err
	}
	propios := map[string]bool{}
	ahora := time.Now()
	for _, e := range entradas {
		n := e.Name()
		if e.IsDir() || !conHashRe.MatchString(n) {
			continue
		}
		propios[n] = true
		destino := filepath.Join(dir, n)
		if os.Chtimes(destino, ahora, ahora) == nil {
			continue
		}
		b, err := fs.ReadFile(dist, n)
		if err != nil {
			return nil, err
		}
		// Archivo aparte y renombrar: el otro proceso puede estar leyendo o escribiendo lo mismo.
		f, err := os.CreateTemp(dir, ".nuevo-*")
		if err != nil {
			return nil, err
		}
		_, err = f.Write(b)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err == nil {
			err = os.Chmod(f.Name(), 0o644)
		}
		if err == nil {
			err = os.Rename(f.Name(), destino)
		}
		if err != nil {
			_ = os.Remove(f.Name())
			return nil, err
		}
	}
	return propios, nil
}

// conAnteriores busca primero en el binario y, para los nombres con hash que ya no trae, en la carpeta.
type conAnteriores struct{ actual, anteriores fs.FS }

func (c conAnteriores) Open(n string) (fs.File, error) {
	f, err := c.actual.Open(n)
	if err != nil && !strings.Contains(n, "/") && conHashRe.MatchString(n) {
		return c.anteriores.Open(n)
	}
	return f, err
}
