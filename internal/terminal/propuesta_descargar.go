package terminal

// «propuesta descargar» (el `gh pr checkout`): el proyecto entero como queda con la propuesta, en una carpeta nueva para
// probarla. Es el código de su @N base y encima sus archivos (antes, los de las que tenga debajo sin entrar). No usa git ni jig
// y no ejecuta nada de lo traído. Como «archivo bajar», no pisa nada y la carpeta no aparece con su nombre hasta estar entera.

import (
	"context"
	"encoding/base64"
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
	"slices"
	"strconv"
	"strings"
)

type capaDePropuesta struct {
	Number   int    `json:"number"`
	Version  int    `json:"version"`
	BaseTx   uint64 `json:"base_tx"`
	Files    int    `json:"files"`
	MergedTx uint64 `json:"merged_tx"`
	Changes  []struct {
		Path string `json:"path"`
		Op   string `json:"op"`
	} `json:"changes"`
	Chain *struct {
		Below []struct {
			Number int `json:"number"`
		} `json:"below"`
		Status string `json:"status"`
	} `json:"chain"`
}

func (p *peticion) leerCapa(ruta string) (capaDePropuesta, error) {
	var x capaDePropuesta
	datos, err := p.api(http.MethodGet, ruta, nil, nil)
	if err != nil {
		return x, err
	}
	if json.Unmarshal(datos, &x) != nil || x.Number == 0 {
		return x, fallo(salidaServidor, ilegibleRespuesta)
	}
	if x.Files > 0 && len(x.Changes) == 0 {
		return x, fallo(salidaServidor, "El servidor no pudo listar los archivos de la propuesta. Vuelve a pedirlo en unos segundos.")
	}
	return x, nil
}

// rutaDePropuesta es rutaBajable y además sin «.jig»: una propuesta no convierte lo bajado en una carpeta de jig.
func rutaDePropuesta(rel string) bool {
	for parte := range strings.SplitSeq(rel, "/") {
		if strings.EqualFold(parte, ".jig") {
			return false
		}
	}
	return rutaBajable(rel)
}

func (p *peticion) propuestaDescargar() error {
	proyecto, err := p.proyecto(0)
	if err != nil {
		return err
	}
	ruta, err := p.propuestaRuta()
	if err != nil {
		return err
	}
	dir := p.valores["en"]
	if dir == "" {
		dir = "."
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return uso("--en tiene que ser una carpeta que ya exista.")
	}
	esta, err := p.leerCapa(ruta)
	if err != nil {
		return err
	}
	rutaDe := func(n int) string { return proyecto + "/proposals/" + strconv.Itoa(n) }

	// De arriba abajo hasta la primera que ya está en la base; se ponen al revés.
	capas := []capaDePropuesta{esta}
	if c := esta.Chain; c != nil {
		for i := len(c.Below) - 1; i >= 0; i-- {
			abajo, err := p.leerCapa(rutaDe(c.Below[i].Number))
			if err != nil {
				return err
			}
			if abajo.MergedTx > 0 && abajo.MergedTx <= esta.BaseTx {
				break
			}
			capas = append(capas, abajo)
		}
		slices.Reverse(capas)
	}

	_, slug, _ := strings.Cut(p.args[0], "/")
	destino := filepath.Join(dir, slug+"-propuesta-"+strconv.Itoa(esta.Number)+"-v"+strconv.Itoa(esta.Version))
	if _, err := os.Lstat(destino); !errors.Is(err, fs.ErrNotExist) {
		return uso("Ya existe " + linea(destino) + ": no se pisa. Di otra carpeta con --en.")
	}

	ctx, cancel := context.WithTimeout(p.ctx, plazoBajada)
	defer cancel()
	res, err := p.pedirArchivo(ctx, proyecto+"/archive/"+url.PathEscape("@"+n10(esta.BaseTx)+".tar.gz"))
	if err != nil {
		return err
	}
	defer res.Body.Close()
	tmp, err := os.MkdirTemp(dir, ".jh-bajando-*")
	if err != nil {
		return fallo(salidaOtro, "No se pudo escribir en esa carpeta.")
	}
	defer func() { _ = os.RemoveAll(tmp) }() // si llegó entera ya no está
	_, enlaces, err := abreCarpeta(io.LimitReader(res.Body, maxArchivoCodigo), tmp)
	if err != nil {
		return err
	}
	raiz, err := os.OpenRoot(tmp)
	if err != nil {
		return fallo(salidaOtro, "No se pudo escribir en esa carpeta.")
	}
	defer raiz.Close()
	cambiados := map[string]bool{}
	for _, capa := range capas {
		if err := p.ponerCapa(ctx, raiz, rutaDe(capa.Number), capa); err != nil {
			return err
		}
		for _, c := range capa.Changes {
			cambiados[c.Path] = true
		}
	}
	// Los archivos se piden a la versión actual: si subió otra mientras tanto, lo bajado mezclaría las dos.
	for _, capa := range capas {
		ahora, err := p.leerCapa(rutaDe(capa.Number))
		if err != nil {
			return err
		}
		if ahora.Version != capa.Version {
			return fallo(salidaOtro, "La propuesta #"+strconv.Itoa(capa.Number)+" subió otra versión mientras se bajaba: no se guardó nada. Repítelo.")
		}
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
	p.di("Guardado en %s: el proyecto como lo deja la versión %d de la propuesta #%d, sobre @%s (%d rutas cambiadas).",
		linea(destino), esta.Version, esta.Number, n10(esta.BaseTx), len(cambiados))
	if len(capas) > 1 {
		var debajo []string
		for _, capa := range capas[:len(capas)-1] {
			debajo = append(debajo, "#"+strconv.Itoa(capa.Number))
		}
		p.di("Va encadenada: lleva también lo de %s.", strings.Join(debajo, ", "))
	}
	p.di("No se ejecutó nada. Es código que puede no haber entrado: léelo antes de correrlo. No es una carpeta de jig: desde aquí no entra nada.")
	if c := esta.Chain; c != nil && c.Status != "" {
		fmt.Fprintln(p.err, linea(c.Status))
	}
	if len(enlaces) > 0 {
		fmt.Fprintf(p.err, p.tr("No se crean enlaces simbólicos; faltan %d:\n"), len(enlaces))
		for _, e := range enlaces[:min(len(enlaces), 20)] {
			fmt.Fprintf(p.err, "  %s\n", linea(e))
		}
	}
	return nil
}

// ponerCapa deja en raiz lo que cambia una propuesta. Primero borra: un renombre trae aparte el borrado de su nombre de antes,
// y donde había una carpeta puede ir ahora un archivo.
func (p *peticion) ponerCapa(ctx context.Context, raiz *os.Root, ruta string, capa capaDePropuesta) error {
	for _, c := range capa.Changes {
		if !rutaDePropuesta(c.Path) {
			return fallo(salidaServidor, "La propuesta trae una ruta que aquí no se escribe ("+linea(c.Path)+"): no se guardó nada.")
		}
		if c.Op != "delete" {
			continue
		}
		if err := raiz.Remove(c.Path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fallo(salidaOtro, "No se pudo quitar "+linea(c.Path)+": no se guardó nada.")
		}
		for d := path.Dir(c.Path); d != "." && raiz.Remove(d) == nil; d = path.Dir(d) { // solo las que quedaron vacías
		}
	}
	for _, c := range capa.Changes {
		if c.Op == "delete" {
			continue
		}
		if err := p.ponerArchivo(ctx, raiz, ruta, c.Path, c.Op == "add"); err != nil {
			return err
		}
	}
	return nil
}

// ponerArchivo escribe un archivo tal como queda con la propuesta. En JSON vienen sus bytes y si es ejecutable; el que no cabe
// (más de 2 MiB) llega tal cual, y entonces conserva el modo que tuviera en la base.
func (p *peticion) ponerArchivo(ctx context.Context, raiz *os.Root, ruta, rel string, nuevo bool) error {
	noSeEscribe := fallo(salidaOtro, "No se pudo escribir "+linea(rel)+" (¿dos nombres que solo cambian en mayúsculas?): no se guardó nada.")
	q := url.Values{"path": {rel}}
	var contenido io.Reader
	modo := os.FileMode(0o644)
	datos, err := p.api(http.MethodGet, ruta+"/file", q, nil)
	var x *falla
	switch {
	case errors.As(err, &x) && x.estado == http.StatusUnprocessableEntity:
		if st, err := raiz.Lstat(rel); err == nil && st.Mode()&0o111 != 0 {
			modo = 0o755
		}
		q.Set("format", "raw")
		res, err := p.pedirArchivo(ctx, ruta+"/file?"+q.Encode())
		if err != nil {
			return err
		}
		defer res.Body.Close()
		contenido = io.LimitReader(res.Body, maxArchivoCodigo)
	case err != nil:
		return err
	default:
		var f struct {
			Executable bool   `json:"executable"`
			Encoding   string `json:"encoding"`
			Content    string `json:"content"`
		}
		if json.Unmarshal(datos, &f) != nil {
			return fallo(salidaServidor, ilegibleRespuesta)
		}
		if f.Executable {
			modo = 0o755
		}
		switch f.Encoding {
		case "utf-8":
			contenido = strings.NewReader(f.Content)
		case "base64":
			b, err := base64.StdEncoding.DecodeString(f.Content)
			if err != nil {
				return fallo(salidaServidor, ilegibleRespuesta)
			}
			contenido = strings.NewReader(string(b))
		default:
			return fallo(salidaServidor, ilegibleRespuesta)
		}
	}
	// Lo que se añade no quita nada: si el sitio está ocupado, falla como al abrir la base.
	if !nuevo {
		if err := raiz.Remove(rel); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return noSeEscribe
		}
	}
	if raiz.MkdirAll(path.Dir(rel), 0o755) != nil {
		return noSeEscribe
	}
	f, err := raiz.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, modo)
	if err != nil {
		return noSeEscribe
	}
	_, errCopia := io.Copy(f, contenido)
	if errCierra := f.Close(); errCopia != nil || errCierra != nil {
		return fallo(salidaServidor, "La descarga se cortó: no se guardó nada.")
	}
	return nil
}
