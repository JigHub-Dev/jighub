package terminal

// Lo de issues que tenía ruta y no orden: las listas de exportaciones y de archivos subidos, y bajar una imagen.

import (
	"net/http"
	"os"
)

func ordenesIssueListasEImagen() []orden {
	return []orden{
		{ruta: "issue exportaciones", args: argsProyecto, opts: optPagina, n: 1, valores: paginadas, hacer: (*peticion).issueExportaciones,
			ayuda: "Las exportaciones de issues que pediste en el proyecto. Cada una se baja con «issue exportacion-bajar»."},
		{ruta: "issue importaciones", args: argsProyecto, opts: optPagina, n: 1, valores: paginadas, hacer: (*peticion).issueImportaciones,
			ayuda: "Los archivos de issues subidos al proyecto y en qué van."},
		{ruta: "issue imagen-bajar", args: argsProyecto + " <id>", opts: "--en ARCHIVO", n: 2, valores: []string{"en"}, sinJSON: true, hacer: (*peticion).issueImagenBajar,
			ayuda: "Guarda una imagen o un adjunto de un issue: el id es el de «-/imagen/ID» o «-/archivo/ID» en el texto. No pisa un archivo que\nya exista."},
	}
}

func (p *peticion) issueExportaciones() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	return lista(p, base+"/issue-exports", q, "No has pedido exportaciones de issues en este proyecto.", func(x exportacionIssues) {
		p.di("%s", partes(linea(x.ID), p.enClaraF(x.State), fecha(x.CreatedAt), n10(uint64(x.Issues))+" issues", linea(x.Error)))
	})
}

func (p *peticion) issueImportaciones() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	return lista(p, base+"/issue-imports", q, "No se han subido archivos de issues a este proyecto.", p.pintarArchivoIssues)
}

func (p *peticion) issueImagenBajar() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	id, err := p.idArg(1)
	if err != nil {
		return err
	}
	destino := p.valores["en"]
	if destino == "" {
		return uso("Falta --en: el archivo donde guardarla.")
	}
	if _, err := os.Lstat(destino); err == nil {
		return uso("Ya existe " + linea(destino) + ": no se pisa.")
	}
	datos, err := p.api(http.MethodGet, base+"/issue-images/"+id, nil, nil)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(destino, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return fallo(salidaOtro, "No se pudo crear "+linea(destino)+".")
	}
	_, err = f.Write(datos)
	if cerrar := f.Close(); err == nil {
		err = cerrar
	}
	if err != nil {
		_ = os.Remove(destino)
		return fallo(salidaOtro, "No se pudo escribir "+linea(destino)+".")
	}
	p.di("%s", linea(destino))
	return nil
}
