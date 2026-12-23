package terminal

// La presentación pública de un proyecto. Todo lo decide /api/v1.

import (
	"strings"
)

func ordenesPresentacion() []orden {
	return []orden{
		{ruta: "proyecto presentacion", args: "<org/proyecto>", opts: "[--descripcion T] [--temas a,b] [--web URL] [--galeria si|no] [--visto M]", n: 1, valores: []string{"descripcion", "temas", "web", "galeria", "visto"}, hacer: (*peticion).proyectoPresentacion,
			ayuda: "Descripción, temas, dirección web y galería de un proyecto. Sin opciones los enseña; con ellas los cambia (pide los ajustes del proyecto; un agente,\npara --galeria, además project.visibility).\n" +
				"Con --visto (la marca que enseña al leerlos) no pisa lo que otro cambió desde entonces."},
	}
}

func (p *peticion) proyectoPresentacion() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	in := map[string]any{}
	if v, ok := p.valores["descripcion"]; ok {
		in["description"] = v
	}
	if v, ok := p.valores["web"]; ok {
		in["homepage"] = v
	}
	if v, ok := p.valores["temas"]; ok {
		in["topics"] = strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ' ' })
	}
	if v, ok := p.valores["galeria"]; ok {
		if v != "si" && v != "no" {
			return uso("--galeria es si o no.")
		}
		in["listed"] = v == "si"
	}
	type presentacion struct {
		Description string   `json:"description"`
		Topics      []string `json:"topics"`
		Homepage    string   `json:"homepage"`
		Listed      bool     `json:"listed"`
	}
	pintar := func(v presentacion) {
		p.di("Descripción: %s", linea(v.Description))
		p.di("Temas: %s", linea(strings.Join(v.Topics, ", ")))
		p.di("Web: %s", linea(v.Homepage))
		if v.Listed {
			p.di("Sale en la galería.")
		} else {
			p.di("No sale en la galería.")
		}
	}
	if len(in) == 0 {
		if _, hay := p.valores["visto"]; hay {
			return uso("--visto va con lo que cambias: --descripcion, --temas, --web o --galeria.")
		}
		return leerConMarca(p, base+"/presentation", pintar)
	}
	return cambiarSiVisto(p, base+"/presentation", in, "proyecto presentacion", pintar)
}
