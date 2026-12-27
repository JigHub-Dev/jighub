package terminal

// `jh propuesta vistos` y `jh cambio vistos`: los archivos de una propuesta o de un @N que marcaste como vistos. En una
// propuesta, uno que cambia en una versión nueva sale sin ver.

import (
	"fmt"
	"net/http"
	"net/url"
)

func ordenesPropuestaVistos() []orden {
	return []orden{
		{ruta: "propuesta vistos", args: "<org/proyecto> <número>", opts: optLista + " [--todos] [--version V]", n: 2,
			valores: append([]string{"version"}, enLista...), marcas: []string{"todos"}, hacer: (*peticion).propuestaVistos,
			ayuda: "Los archivos de la propuesta y cuáles marcaste como vistos. --poner los marca (--todos, todos), --quitar los desmarca.\nUn archivo que cambia en una versión nueva vuelve a salir sin ver. Es solo tuyo: no avisa a nadie ni cuenta como revisión."},
		{ruta: "cambio vistos", args: "<org/proyecto> <@N>", opts: optLista + " [--todos]", n: 2,
			valores: enLista, marcas: []string{"todos"}, hacer: (*peticion).cambioVistos,
			ayuda: "Los archivos de un @N y cuáles marcaste como vistos, las mismas marcas que la web. --poner los marca (--todos, todos), --quitar los\ndesmarca. Es solo tuyo: no avisa a nadie ni cuenta como revisión."},
	}
}

type vistosAPI struct {
	Version int `json:"version"`
	Tx      int `json:"tx"`
	Viewed  int `json:"viewed"`
	Total   int `json:"total"`
	Files   []struct {
		Path   string `json:"path"`
		Viewed bool   `json:"viewed"`
	} `json:"files"`
}

func (p *peticion) propuestaVistos() error {
	ruta, err := p.propuestaRuta()
	if err != nil {
		return err
	}
	version := 0
	q := url.Values{}
	if v, ok := p.valores["version"]; ok {
		n, err := numero(v, "--version")
		if err != nil {
			return err
		}
		version = int(n)
		q.Set("version", v)
	}
	return p.vistos(ruta+"/viewed", q, map[string]any{"version": version})
}

func (p *peticion) cambioVistos() error {
	ruta, err := p.cambioRuta()
	if err != nil {
		return err
	}
	return p.vistos(ruta+"/viewed", nil, map[string]any{})
}

// vistos lee las marcas o, con --poner, --quitar o --todos, las cambia. cuerpo trae lo que la ruta pide además.
func (p *peticion) vistos(ruta string, q url.Values, cuerpo map[string]any) error {
	pinta := func(x vistosAPI) {
		de := fmt.Sprintf(p.tr("Versión %d"), x.Version)
		if x.Tx > 0 {
			de = fmt.Sprintf("@%d", x.Tx)
		}
		p.di("%s: vistos %d de %d archivos.", de, x.Viewed, x.Total)
		for _, f := range x.Files {
			marca := p.tr("sin ver")
			if f.Viewed {
				marca = p.tr("visto")
			}
			p.di("%s", partes(marca, linea(f.Path)))
		}
	}
	_, poniendo := p.valores["poner"]
	_, quitando := p.valores["quitar"]
	if !poniendo && !quitando && !p.marcas["todos"] {
		return leer(p, ruta, q, pinta)
	}
	cuerpo["all"] = p.marcas["todos"]
	if poniendo || quitando {
		poner, quitar, err := p.ponerQuitar()
		if err != nil {
			return err
		}
		if p.marcas["todos"] || len(poner) > 0 && len(quitar) > 0 {
			return uso("Una cosa cada vez: --poner, --quitar o --todos.")
		}
		if len(quitar) > 0 {
			cuerpo["paths"], cuerpo["viewed"] = quitar, false
		} else {
			cuerpo["paths"] = poner
		}
	}
	return hecho(p, http.MethodPut, ruta, nil, cuerpo, pinta)
}
