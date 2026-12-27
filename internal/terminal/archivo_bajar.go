package terminal

// `jh archivo bajar`: un archivo o una carpeta del proyecto en un @N, puestos en esta máquina sin clonar. De la carpeta, el
// servidor manda un tar.gz que aquí se abre sin fiarse de él: nada se escribe fuera de la carpeta nueva, no se crea ningún enlace
// y no aparece con su nombre hasta que llegó entera.

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode"
)

// maxEntradasCarpeta sobra sobre el tope de la instalación (50 000 archivos y sus carpetas).
const maxEntradasCarpeta = 200_000

// maxRellenoTar es lo que se admite detrás del final del tar.
const maxRellenoTar = 1 << 20

// rutaBajable dice si una ruta del proyecto se puede escribir en esta máquina: dentro de donde se diga, sin «.git» (que git
// obedecería) y sin caracteres de control.
func rutaBajable(rel string) bool {
	return rel != "." && path.Clean(rel) == rel && !strings.ContainsFunc(rel, unicode.IsControl) && mudanzaRutaSegura(rel)
}

func (p *peticion) archivoBajar() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	ruta := strings.Trim(p.args[1], "/")
	if !rutaBajable(ruta) {
		return uso("Di la ruta de un archivo o una carpeta del proyecto, como src/web. El proyecto entero se baja con «proyecto descargar».")
	}
	dir := p.valores["en"]
	if dir == "" {
		dir = "."
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return uso("--en tiene que ser una carpeta que ya exista.")
	}
	destino := filepath.Join(dir, path.Base(ruta))
	if _, err := os.Lstat(destino); !errors.Is(err, fs.ErrNotExist) {
		return uso("Ya existe " + linea(destino) + ": no se pisa. Di otra carpeta con --en.")
	}
	q := url.Values{}
	p.troncoLeido(q)
	if err := p.refCambio(q); err != nil {
		return err
	}
	lista := url.Values{"path": {ruta}, "limit": {"1"}}
	for k, v := range q {
		lista[k] = v
	}
	datos, err := p.api(http.MethodGet, base+"/tree", lista, nil)
	if err != nil {
		var x *falla
		if !errors.As(err, &x) || x.salida != salidaNoExiste && x.estado != http.StatusBadRequest && x.estado != http.StatusUnprocessableEntity {
			return err
		}
		q.Set("path", ruta) // no es una carpeta: o es un archivo o no está
		return conPista(p.archivoGuardar(base, destino, q), p.pistaRuta(p.args[0], ruta))
	}
	var arbol struct {
		Tx uint64 `json:"tx"`
	}
	if json.Unmarshal(datos, &arbol) != nil || arbol.Tx == 0 {
		return fallo(salidaServidor, "No entendimos la respuesta del servidor.")
	}
	pide := url.Values{"path": {ruta}}
	if v := q.Get("trunk"); v != "" {
		pide.Set("trunk", v)
	}
	ctx, cancel := context.WithTimeout(p.ctx, plazoBajada)
	defer cancel()
	// Por su número: lo que entre mientras tanto no mezcla dos puntas.
	res, err := p.pedirArchivo(ctx, base+"/archive/"+url.PathEscape("@"+n10(arbol.Tx)+".tar.gz")+"?"+pide.Encode())
	if err != nil {
		return err
	}
	defer res.Body.Close()
	tmp, err := os.MkdirTemp(dir, ".jh-bajando-*")
	if err != nil {
		return fallo(salidaOtro, "No se pudo escribir en esa carpeta.")
	}
	defer func() { _ = os.RemoveAll(tmp) }() // si llegó entera ya no está
	archivos, enlaces, err := abreCarpeta(io.LimitReader(res.Body, maxArchivoCodigo), tmp)
	if err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o755); err != nil {
		return fallo(salidaOtro, "No se pudo guardar "+linea(destino)+".")
	}
	if _, err := os.Lstat(destino); !errors.Is(err, fs.ErrNotExist) {
		return fallo(salidaOtro, "No se guardó: "+linea(destino)+" apareció mientras se bajaba.")
	}
	if err := os.Rename(tmp, destino); err != nil {
		return fallo(salidaOtro, "No se pudo guardar "+linea(destino)+".")
	}
	p.di("Guardado en %s (%d archivos), leído en @%s.", linea(destino), archivos, n10(arbol.Tx))
	if len(enlaces) > 0 {
		fmt.Fprintf(p.err, "No se crean enlaces simbólicos; faltan %d:\n", len(enlaces))
		for _, e := range enlaces[:min(len(enlaces), 20)] {
			fmt.Fprintf(p.err, "  %s\n", linea(e))
		}
	}
	return nil
}

// abreCarpeta escribe en dir (una carpeta nueva y vacía) lo que trae el tar.gz, sin su primer tramo. Los enlaces no se crean: se
// devuelven. Ante cualquier cosa rara no sigue: quien llama borra dir.
func abreCarpeta(r io.Reader, dir string) (archivos int, enlaces []string, err error) {
	cortada := fallo(salidaServidor, "La descarga se cortó o no es lo que se esperaba: no se guardó nada.")
	gz, err := gzip.NewReader(r)
	if err != nil {
		return 0, nil, cortada
	}
	raiz, err := os.OpenRoot(dir) // ni una ruta rara ni un enlace sacan la escritura de aquí
	if err != nil {
		return 0, nil, fallo(salidaOtro, "No se pudo escribir en esa carpeta.")
	}
	defer raiz.Close()
	tr, total := tar.NewReader(gz), int64(0)
	for entradas := 0; ; entradas++ {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil || entradas >= maxEntradasCarpeta {
			return 0, nil, cortada
		}
		_, rel, _ := strings.Cut(h.Name, "/")
		rel = strings.TrimSuffix(rel, "/")
		if rel == "" {
			continue // la carpeta de arriba
		}
		if !rutaBajable(rel) {
			return 0, nil, fallo(salidaServidor, "La carpeta trae una ruta que aquí no se escribe ("+linea(rel)+"): no se guardó nada.")
		}
		noSeEscribe := fallo(salidaOtro, "No se pudo escribir "+linea(rel)+" (¿dos nombres que solo cambian en mayúsculas?): no se guardó nada.")
		switch h.Typeflag {
		case tar.TypeSymlink:
			enlaces = append(enlaces, rel)
		case tar.TypeDir:
			if raiz.MkdirAll(rel, 0o755) != nil {
				return 0, nil, noSeEscribe
			}
		case tar.TypeReg:
			// Se compara antes de sumar: un tamaño declarado enorme daría la vuelta al total.
			if h.Size < 0 || h.Size > maxArchivoCodigo-total {
				return 0, nil, fallo(salidaServidor, "La carpeta pasa de 2 GiB: no se guardó.")
			}
			total += h.Size
			if raiz.MkdirAll(path.Dir(rel), 0o755) != nil {
				return 0, nil, noSeEscribe
			}
			modo := os.FileMode(0o644)
			if h.Mode&0o111 != 0 {
				modo = 0o755
			}
			f, err := raiz.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, modo)
			if err != nil {
				return 0, nil, noSeEscribe
			}
			_, errCopia := io.Copy(f, tr)
			if errCierra := f.Close(); errCopia != nil || errCierra != nil {
				return 0, nil, cortada
			}
			archivos++
		default:
			return 0, nil, cortada
		}
	}
	// El resto del gzip lleva su suma: leerlo es saber que llegó entero. Detrás del tar solo va relleno.
	if n, err := io.Copy(io.Discard, io.LimitReader(gz, maxRellenoTar+1)); err != nil || n > maxRellenoTar {
		return 0, nil, cortada
	}
	return archivos, enlaces, nil
}
