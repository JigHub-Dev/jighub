package terminal

import (
	"net/http"
	"net/url"
)

// Ver las diferencias por celdas de un cuaderno, un CSV o un TSV y comentar una celda o una fila
// (docs/diseno/CAMBIOS-POR-CELDAS.md). Las respuestas van con «comentar --hilo».

func ordenesCeldas() []orden {
	const opts = optTexto + " --ruta R --celda N [--viejo]"
	const ayuda = "Comenta una celda de un cuaderno o una fila de un CSV o TSV (N desde 1, sin contar el encabezado; --viejo, una que se quitó)."
	valores := append([]string{"ruta", "celda"}, conTexto...)
	const ver = "Las diferencias de un cuaderno, un CSV, un TSV, un Markdown, un mapa o un .stl por celdas, filas o bloques en vez de por líneas."
	return []orden{
		{ruta: "cambio celda ver", args: "<org/proyecto> <@N>", opts: "--ruta R", n: 2, valores: []string{"ruta"}, hacer: (*peticion).cambioCeldaVer, ayuda: ver},
		{ruta: "propuesta celda ver", args: "<org/proyecto> <número>", opts: "--ruta R", n: 2, valores: []string{"ruta"}, hacer: (*peticion).propuestaCeldaVer, ayuda: ver},
		{ruta: "cambio celda comentar", args: "<org/proyecto> <@N>", opts: opts, n: 2, valores: valores, marcas: []string{"viejo"}, hacer: (*peticion).cambioCeldaComentar, ayuda: ayuda},
		{ruta: "propuesta celda comentar", args: "<org/proyecto> <número>", opts: opts, n: 2, valores: valores, marcas: []string{"viejo"}, hacer: (*peticion).propuestaCeldaComentar, ayuda: ayuda},
	}
}

func (p *peticion) cambioCeldaVer() error {
	ruta, err := p.cambioRuta()
	if err != nil {
		return err
	}
	return p.verCeldas(ruta)
}

func (p *peticion) propuestaCeldaVer() error {
	ruta, err := p.propuestaRuta()
	if err != nil {
		return err
	}
	return p.verCeldas(ruta)
}

func (p *peticion) verCeldas(ruta string) error {
	archivo := p.valores["ruta"]
	if archivo == "" {
		return uso("Falta --ruta con un archivo .ipynb, .csv, .tsv o .md.")
	}
	q := url.Values{"cells": {"true"}, "path": {archivo}}
	if !p.json() { // con --json va la comparación por dentro
		q.Set("format", "text")
	}
	return leer(p, ruta+"/diff", q, func(res struct {
		Text string `json:"text"`
	}) {
		p.di("%s", bloque(res.Text))
	})
}

func (p *peticion) cambioCeldaComentar() error {
	ruta, err := p.cambioRuta()
	if err != nil {
		return err
	}
	return p.comentarCelda(ruta)
}

func (p *peticion) propuestaCeldaComentar() error {
	ruta, err := p.propuestaRuta()
	if err != nil {
		return err
	}
	return p.comentarCelda(ruta)
}

func (p *peticion) comentarCelda(ruta string) error {
	texto, err := p.texto("texto", true)
	if err != nil {
		return err
	}
	archivo, celda := p.valores["ruta"], p.valores["celda"]
	if archivo == "" || celda == "" {
		return uso("Para comentar una celda van --ruta y --celda juntas.")
	}
	n, err := numero(celda, "--celda")
	if err != nil {
		return err
	}
	lado := "new"
	if p.marcas["viejo"] {
		lado = "old"
	}
	in := map[string]any{"body": texto, "path": archivo, "side": lado, "cell": n}
	return hecho(p, http.MethodPost, ruta+"/comments", nil, in, func(c publicado) {
		p.di("%s", c.diciendo("", p.tr))
		if c.URL != "" {
			p.di("%s", linea(c.URL))
		}
	})
}
