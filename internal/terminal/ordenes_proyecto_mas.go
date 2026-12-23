package terminal

// Las propiedades de un proyecto y probar una regla antes de crearla.

import (
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/terminalid"
)

const optRegla = "--cuando abierto|etiquetado|arreglado|cerrado|parado --hacer asignar|mover|etiquetar|archivar|avisar|encolar|vencer|soltar [--prioridad alta|normal|baja] [--etiqueta E] [--poner-etiqueta E] [--a QUIEN] [--tablero N] [--campo C] [--columna O] [--dias N]"

func ordenesProyectoMas() []orden {
	return []orden{
		{ruta: "proyecto propiedades", args: argsProyecto, opts: "[--poner NOMBRE=VALOR,...]", n: 1, valores: []string{"poner"}, hacer: (*peticion).proyectoPropiedades,
			ayuda: "Las propiedades de un proyecto y las obligatorias que le faltan. Con --poner las cambia (NOMBRE= quita el valor) y deja las demás."},
		{ruta: "regla probar", args: argsProyecto, opts: optRegla, n: 1,
			valores: []string{"cuando", "hacer", "etiqueta", "poner-etiqueta", "a", "tablero", "campo", "columna", "dias", "prioridad"}, hacer: (*peticion).reglaProbar,
			ayuda: "Enseña sobre qué issues actuaría hoy una regla, sin crearla ni cambiar nada. Las mismas opciones que «regla crear»."},
	}
}

func (p *peticion) proyectoPropiedades() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	metodo, cuerpo := http.MethodGet, any(nil)
	if v, ok := p.valores["poner"]; ok {
		props := map[string]string{}
		for _, par := range separados(v) {
			nombre, valor, ok := strings.Cut(par, "=")
			if !ok || nombre == "" {
				return uso("--poner es NOMBRE=VALOR, separados por comas.")
			}
			props[nombre] = valor
		}
		if len(props) == 0 {
			return uso("--poner es NOMBRE=VALOR, separados por comas.")
		}
		metodo, cuerpo = http.MethodPatch, map[string]any{"properties": props}
	}
	return hecho(p, metodo, base+"/properties", nil, cuerpo, func(x struct {
		Properties map[string]string `json:"properties"`
		Missing    []string          `json:"missing"`
	}) {
		if len(x.Properties) == 0 {
			p.di("No tiene propiedades puestas.")
		}
		nombres := make([]string, 0, len(x.Properties))
		for n := range x.Properties {
			nombres = append(nombres, n)
		}
		slices.Sort(nombres)
		for _, n := range nombres {
			p.di("%s=%s", linea(n), linea(x.Properties[n]))
		}
		if len(x.Missing) > 0 {
			p.di("Faltan obligatorias: %s", linea(strings.Join(x.Missing, ", ")))
			p.di("Se ponen con: %s proyecto propiedades %s --poner %s=VALOR (los valores que admite: «%s propiedad lista» de la organización).",
				terminalid.Nombre, linea(p.args[0]), linea(x.Missing[0]), terminalid.Nombre)
		}
	})
}

func (p *peticion) reglaProbar() error {
	ruta, err := p.reglasRuta()
	if err != nil {
		return err
	}
	cuerpo, err := p.reglaCuerpo()
	if err != nil {
		return err
	}
	q := url.Values{}
	for k, v := range cuerpo {
		switch x := v.(type) {
		case string:
			q.Set(k, x)
		case uint64:
			q.Set(k, strconv.FormatUint(x, 10))
		}
	}
	return leer(p, ruta+"/preview", q, func(x struct {
		Total  int  `json:"total"`
		Capped bool `json:"capped"`
		Issues []struct {
			Number int    `json:"number"`
			Title  string `json:"title"`
		} `json:"issues"`
	}) {
		mas := ""
		if x.Capped {
			mas = " o más"
		}
		p.di("Actuaría sobre %d issues%s.", x.Total, mas)
		for _, i := range x.Issues {
			p.di("  #%d  %s", i.Number, linea(i.Title))
		}
	})
}
