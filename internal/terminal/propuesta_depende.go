package terminal

// Dependencias entre propuestas: «depende de #N».

import (
	"net/http"
	"strconv"
	"strings"
)

func ordenesPropuestaDepende() []orden {
	return []orden{
		{ruta: "propuesta depende", args: "<org/proyecto> <número>", opts: "[--de N | --quitar N]", n: 2, valores: []string{"de", "quitar"},
			hacer: (*peticion).propuestaDepende, ayuda: "De qué propuestas depende una. --de N hace que no entre antes que la #N (sin estar hecha sobre ella); --quitar N lo quita (la que puso quien puede unir solo la quita quien puede unir; un agente solo quita las que puso él); sin ninguno dice de cuáles depende y cuáles la esperan."},
	}
}

type otraPropuesta struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	State  string `json:"state"`
}

type dependenciasDePropuesta struct {
	DependsOn []otraPropuesta `json:"depends_on"`
	Blocks    []otraPropuesta `json:"blocks"`
	Blocked   bool            `json:"blocked"`
}

var estadoDeDependencia = map[string]string{"open": "abierta", "draft": "borrador", "merged": "ya entró", "closed": "cerrada sin unir", "reverted": "entró y se revirtió"}

func (p *peticion) propuestaDepende() error {
	ruta, err := p.propuestaRuta()
	if err != nil {
		return err
	}
	ruta += "/dependencies"
	decir := func(x dependenciasDePropuesta) {
		if len(x.DependsOn) == 0 {
			p.di("No depende de ninguna.")
		}
		for _, d := range x.DependsOn {
			p.di("Depende de #%d (%s): %s", d.Number, p.tr(estadoDeDependencia[d.State]), linea(d.Title))
		}
		for _, d := range x.Blocks {
			p.di("La espera #%d (%s): %s", d.Number, p.tr(estadoDeDependencia[d.State]), linea(d.Title))
		}
		if x.Blocked {
			p.di("No se puede unir todavía.")
		}
	}
	de, pone := p.valores["de"]
	sin, quita := p.valores["quitar"]
	if pone && quita {
		return uso("--de y --quitar no van juntos.")
	}
	if !pone && !quita {
		return leer(p, ruta, nil, decir)
	}
	metodo, valor := http.MethodPut, de
	if quita {
		metodo, valor = http.MethodDelete, sin
	}
	n, err := numero(strings.TrimPrefix(strings.TrimSpace(valor), "#"), "El número de la otra propuesta")
	if err != nil {
		return err
	}
	return hecho(p, metodo, ruta+"/"+strconv.FormatUint(n, 10), nil, nil, decir)
}
