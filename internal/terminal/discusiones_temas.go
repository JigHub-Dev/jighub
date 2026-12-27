package terminal

// Seguir las discusiones de una categoría o de una etiqueta desde la terminal.

import (
	"net/http"
	"net/url"
)

func ordenesDiscusionesSeguidas() []orden {
	return []orden{
		{ruta: "discusion siguiendo", args: "<org/proyecto>", n: 1, hacer: (*peticion).discusionSiguiendo,
			ayuda: "Lo que sigues en las discusiones de un proyecto."},
		{ruta: "discusion categorias seguir", args: "<org/proyecto> <categoría>", n: 2, hacer: (*peticion).categoriaSeguir,
			ayuda: "Te avisa de las discusiones nuevas de una categoría, también de los anuncios."},
		{ruta: "discusion categorias dejar", args: "<org/proyecto> <categoría>", n: 2, hacer: (*peticion).categoriaDejar,
			ayuda: "Deja de avisarte de las discusiones nuevas de una categoría."},
		{ruta: "discusion etiquetas seguir", args: "<org/proyecto> <etiqueta>", n: 2, hacer: (*peticion).etiquetaDiscusionSeguir,
			ayuda: "Te avisa de las discusiones que lleven una etiqueta."},
		{ruta: "discusion etiquetas dejar", args: "<org/proyecto> <etiqueta>", n: 2, hacer: (*peticion).etiquetaDiscusionDejar,
			ayuda: "Deja de avisarte de las discusiones de una etiqueta."},
	}
}

func (p *peticion) etiquetaDiscusionSeguir() error {
	return p.etiquetaDiscusionAvisos(http.MethodPut, p.tr("Te avisaremos de las discusiones que lleven esa etiqueta."))
}

func (p *peticion) etiquetaDiscusionDejar() error {
	return p.etiquetaDiscusionAvisos(http.MethodDelete, p.tr("Ya no sigues esa etiqueta."))
}

func (p *peticion) etiquetaDiscusionAvisos(metodo, dicho string) error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	nombre := p.args[1]
	if nombre == "" || nombre == "." || nombre == ".." {
		return uso("Di el nombre de la etiqueta.")
	}
	return hecho(p, metodo, base+"/discussion-labels/"+url.PathEscape(nombre)+"/follow", nil, nil, func(struct{}) { p.di("%s", dicho) })
}

func (p *peticion) categoriaSeguir() error {
	return p.categoriaAvisos(http.MethodPut, p.tr("Te avisaremos de las discusiones nuevas de esa categoría."))
}

func (p *peticion) categoriaDejar() error {
	return p.categoriaAvisos(http.MethodDelete, p.tr("Ya no sigues esa categoría."))
}

func (p *peticion) categoriaAvisos(metodo, dicho string) error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	slug, err := p.idArg(1)
	if err != nil {
		return err
	}
	return hecho(p, metodo, base+"/discussion-categories/"+slug+"/follow", nil, nil, func(struct{}) { p.di("%s", dicho) })
}

func (p *peticion) discusionSiguiendo() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return leer(p, base+"/discussion-follows", nil, func(d struct {
		Data []struct {
			Kind string `json:"kind"`
			Key  string `json:"key"`
			Name string `json:"name"`
		} `json:"data"`
	}) {
		if len(d.Data) == 0 {
			p.di("No sigues nada en las discusiones de ese proyecto.")
		}
		for _, f := range d.Data {
			clase := p.tr("categoría")
			if f.Kind == "label" {
				clase = "etiqueta"
			}
			p.di("%s", partes(clase+" "+linea(f.Key), linea(f.Name)))
		}
	})
}
