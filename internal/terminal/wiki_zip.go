package terminal

// «pagina importar» y «pagina descargar»: traer la wiki de una carpeta o un zip y llevársela entera.

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// wikiZipSube es lo más que pesa el zip que admite el servidor.
const wikiZipSube = 16 << 20

// wikiZipBaja es lo más que se escribe al descargar una wiki.
const wikiZipBaja = 256 << 20

// zipDeCarpeta junta las páginas y las imágenes de dir. No sigue enlaces ni entra en carpetas ocultas.
func zipDeCarpeta(dir string) ([]byte, int, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, 0, uso("No se pudo abrir esa carpeta.")
	}
	defer root.Close()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	n := 0
	err = fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return uso("No se pudo leer «" + linea(name) + "».")
		}
		if name != "." && strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		switch strings.ToLower(filepath.Ext(name)) {
		case ".md", ".markdown", ".png", ".jpg", ".jpeg", ".gif", ".webp":
		default:
			return nil
		}
		data, err := root.ReadFile(name)
		if err != nil {
			return uso("No se pudo leer «" + linea(name) + "».")
		}
		f, err := zw.Create(name)
		if err != nil {
			return err
		}
		if _, err := f.Write(data); err != nil {
			return err
		}
		n++
		if buf.Len() > wikiZipSube {
			return uso("Lo que hay en esa carpeta pasa de 16 MiB comprimido. Súbelo por partes: lo que ya esté no se duplica.")
		}
		return nil
	})
	if err != nil {
		return nil, 0, err
	}
	if err := zw.Close(); err != nil {
		return nil, 0, err
	}
	return buf.Bytes(), n, nil
}

func (p *peticion) paginaImportar() error {
	base, err := p.wikiRuta()
	if err != nil {
		return err
	}
	origen := p.args[1]
	info, err := os.Stat(origen)
	if err != nil {
		return uso("No se pudo abrir «" + linea(origen) + "».")
	}
	var data []byte
	if info.IsDir() {
		var n int
		if data, n, err = zipDeCarpeta(origen); err != nil {
			return err
		}
		if n == 0 {
			return uso("En esa carpeta no hay páginas .md ni imágenes.")
		}
	} else {
		f, err := abrir(origen)
		if err != nil {
			return err
		}
		defer f.Close()
		if data, err = io.ReadAll(io.LimitReader(f, wikiZipSube+1)); err != nil {
			return uso("No se pudo leer «" + linea(origen) + "».")
		}
	}
	if len(data) > wikiZipSube {
		return uso("El zip pasa de 16 MiB. Súbelo por partes: lo que ya esté no se duplica.")
	}
	datos, err := p.enviar(http.MethodPost, base+"/import", nil, data, map[string]string{"Content-Type": "application/zip"})
	if err != nil {
		return err
	}
	type informe struct {
		Created  int `json:"created"`
		Existing int `json:"existing"`
		Images   int `json:"images"`
		Skipped  []struct {
			Title string `json:"title"`
			Why   string `json:"why"`
		} `json:"skipped"`
		Left []string `json:"left"`
		More int      `json:"more"`
	}
	return pintarRespuesta(p, datos, func(r informe) {
		p.di("Páginas nuevas: %d. Ya estaban (no se tocaron): %d. Imágenes y archivos nuevos: %d.", r.Created, r.Existing, r.Images)
		for _, s := range r.Skipped {
			p.di("No entró: %s", partes(linea(s.Title), linea(s.Why)))
		}
		for _, f := range r.Left {
			p.di("No entró: %s", linea(f))
		}
		if r.More > 0 {
			p.di("Y %d archivos más.", r.More)
		}
	})
}

func (p *peticion) paginaDescargar() error {
	base, err := p.wikiRuta()
	if err != nil {
		return err
	}
	destino, dado := p.valores["a"]
	if !dado {
		destino = "wiki-" + strings.ReplaceAll(strings.Trim(p.args[0], "/"), "/", "-") + ".zip"
	}
	if destino == "" {
		return uso("Falta el archivo de --a.")
	}
	ctx, cancel := context.WithTimeout(p.ctx, plazoBajada)
	defer cancel()
	res, err := p.pedirArchivo(ctx, base+"/zip")
	if err != nil {
		return err
	}
	defer res.Body.Close()
	f, err := os.OpenFile(destino, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return uso("No se pudo crear «" + linea(destino) + "» (¿ya existe?). Di otro con --a.")
	}
	n, err := io.Copy(f, io.LimitReader(res.Body, wikiZipBaja))
	if cerrar := f.Close(); err == nil {
		err = cerrar
	}
	// Un zip cortado a medias no tiene índice: no se deja como bueno.
	if err == nil {
		var z *zip.ReadCloser
		if z, err = zip.OpenReader(destino); err == nil {
			err = z.Close()
		}
	}
	if err != nil {
		_ = os.Remove(destino) // lo acaba de crear esta orden
		return fallo(salidaServidor, "La descarga llegó incompleta: no se guardó nada. Repítelo.")
	}
	p.di("Guardada en %s (%d bytes).", linea(destino), n)
	return nil
}
