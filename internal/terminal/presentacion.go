package terminal

// La presentación pública de un proyecto. Todo lo decide /api/v1.

import (
	"strings"
)

func ordenesPresentacion() []orden {
	return []orden{
		{ruta: "proyecto presentacion", args: "<org/proyecto>", opts: "[--descripcion T] [--temas a,b] [--web URL] [--visto M]", n: 1, valores: []string{"descripcion", "temas", "web", "visto"}, hacer: (*peticion).proyectoPresentacion,
			ayuda: "Descripción, temas y dirección web de un proyecto. Sin opciones los enseña; con ellas los cambia (pide los ajustes del proyecto).\n" +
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
	type presentacion struct {
		Description string   `json:"description"`
		Topics      []string `json:"topics"`
		Homepage    string   `json:"homepage"`
	}
	pintar := func(v presentacion) {
		p.di("Descripción: %s", linea(v.Description))
		p.di("Temas: %s", linea(strings.Join(v.Topics, ", ")))
		p.di("Web: %s", linea(v.Homepage))
	}
	if len(in) == 0 {
		if _, hay := p.valores["visto"]; hay {
			return uso("--visto va con lo que cambias: --descripcion, --temas o --web.")
		}
		return leerConMarca(p, base+"/presentation", pintar)
	}
	return cambiarSiVisto(p, base+"/presentation", in, "proyecto presentacion", pintar)
}
