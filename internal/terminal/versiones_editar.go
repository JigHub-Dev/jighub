package terminal

import "net/http"

// ---- cambiar, borrar y rehacer una versión ----

func (p *peticion) versionEditar() error {
	ruta, err := p.etiquetaRuta()
	if err != nil {
		return err
	}
	in := map[string]any{}
	if v, ok := p.valores["titulo"]; ok {
		in["title"] = v
	}
	notas, hay := p.valores["notas"]
	if de, ok := p.valores["notas-de"]; ok {
		if hay {
			return uso("Usa --notas o --notas-de, no los dos.")
		}
		if notas, err = p.leerArchivo(de, maxTexto); err != nil {
			return err
		}
		hay = true
	}
	if hay {
		in["notes"] = notas
	}
	if p.marcas["previa"] && p.marcas["definitiva"] {
		return uso("Usa --previa o --definitiva, no las dos.")
	}
	if p.marcas["previa"] || p.marcas["definitiva"] {
		in["prerelease"] = p.marcas["previa"]
	}
	if p.marcas["ultima"] && p.marcas["no-ultima"] {
		return uso("Usa --ultima o --no-ultima, no las dos.")
	}
	if p.marcas["ultima"] || p.marcas["no-ultima"] {
		in["latest"] = p.marcas["ultima"]
	}
	if len(in) == 0 {
		return uso("Di qué cambias: --titulo, --notas, --notas-de, --previa, --definitiva, --ultima o --no-ultima.")
	}
	if v := p.valores["visto"]; v != "" {
		in["text_version"] = v
	}
	return hecho(p, http.MethodPatch, ruta, nil, in, func(v version) { p.di("Guardada %s: %s", linea(v.Tag), linea(v.URL)) })
}

func (p *peticion) versionBorrar() error {
	ruta, err := p.etiquetaRuta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodDelete, ruta, nil, nil, func(struct{}) { p.di("Borrado el borrador %s.", linea(p.args[1])) })
}

func (p *peticion) versionRehacer() error {
	ruta, err := p.etiquetaRuta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPost, ruta+"/rebuild", nil, nil, func(v version) { p.di("Preparando los archivos de %s: %s", linea(v.Tag), linea(v.URL)) })
}
