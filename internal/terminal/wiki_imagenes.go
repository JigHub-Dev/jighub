package terminal

// «pagina imagenes», «pagina imagen bajar» y «pagina imagen subir»: las imágenes de la wiki. Borrarlas es definitivo y se hace en la web.

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

type imagenWiki struct {
	Name     string `json:"name"`
	By       string `json:"by"`
	Markdown string `json:"markdown"`
}

func (p *peticion) paginaImagenes() error {
	base, err := p.wikiRuta()
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	return lista(p, base+"/images", q, "La wiki no tiene imágenes.", func(i imagenWiki) {
		p.di("%s", partes(linea(i.Markdown), arroba(i.By)))
	})
}

func (p *peticion) paginaImagenSubir() error {
	base, err := p.wikiRuta()
	if err != nil {
		return err
	}
	datos, _, err := leerParaSubir(p.args[1], maxImagen)
	if err != nil {
		return err
	}
	nombre := p.valores["nombre"]
	if nombre == "" {
		nombre = strings.TrimSuffix(filepath.Base(p.args[1]), filepath.Ext(p.args[1]))
	}
	in := map[string]string{"name": nombre, "content_base64": base64.StdEncoding.EncodeToString(datos)}
	return hecho(p, http.MethodPost, base+"/images", nil, in, func(i imagenWiki) {
		p.di("Imagen subida. Para enseñarla, escribe esto en una página:")
		p.di("%s", linea(i.Markdown))
	})
}

// paginaImagenBajar guarda una imagen en un archivo nuevo. Vale el id suelto o el «-/imagen/…» con que la nombra una página.
func (p *peticion) paginaImagenBajar() error {
	base, err := p.wikiRuta()
	if err != nil {
		return err
	}
	if i := strings.LastIndex(p.args[1], "-/imagen/"); i >= 0 {
		p.args[1] = strings.TrimRight(p.args[1][i+len("-/imagen/"):], ")")
	}
	id, err := p.idArg(1)
	if err != nil {
		return err
	}
	destino := p.valores["a"]
	if destino == "" {
		return uso("Di con --a en qué archivo nuevo guardarla.")
	}
	ctx, cancel := context.WithTimeout(p.ctx, plazoBajada)
	defer cancel()
	res, err := p.pedirArchivo(ctx, base+"/images/"+id)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	f, err := os.OpenFile(destino, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return uso("No se pudo crear «" + linea(destino) + "» (¿ya existe?). Di otro con --a.")
	}
	n, err := io.Copy(f, io.LimitReader(res.Body, 32<<20))
	if cerrar := f.Close(); err == nil {
		err = cerrar
	}
	if err != nil {
		_ = os.Remove(destino) // lo acaba de crear esta orden
		return fallo(salidaServidor, "La descarga llegó incompleta: no se guardó nada. Repítelo.")
	}
	p.di("Guardada en %s (%d bytes).", linea(destino), n)
	return nil
}
