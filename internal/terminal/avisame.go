package terminal

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Las funciones y líneas de un proyecto que avisan al cambiar. Son de personas: a un agente la API se lo niega.

func ordenesVigilarCodigo() []orden {
	return []orden{
		{ruta: "vigilar codigo", args: "<org/proyecto> [ruta]", opts: "[--funcion NOMBRE] [--lineas 10-30] [--usos] [--quitar ID]", n: 1, mas: 1,
			valores: []string{"funcion", "lineas", "quitar"}, marcas: []string{"usos"}, hacer: (*peticion).vigilarCodigo,
			ayuda: "Avisarme si cambia una función o unas líneas. Sin ruta enseña lo que sigues; con ruta y --funcion (o --lineas) empiezas a\nseguirlo, y --quitar ID lo deja. Las líneas se siguen aunque se muevan; si no se puede, avisa el archivo entero y lo dice. Con\n--usos (solo con --funcion) el aviso nombra quién la usa en los proyectos que lees. Solo para personas. Ejemplo: jh vigilar codigo acme/api internal/server.go --funcion Server.handle"},
	}
}

type vigiliaCodigo struct {
	ID        string `json:"id"`
	Path      string `json:"path"`
	Symbol    string `json:"symbol"`
	FromLine  int    `json:"from_line"`
	ToLine    int    `json:"to_line"`
	WholeFile bool   `json:"whole_file"`
	WithUsers bool   `json:"with_users"`
}

func (p *peticion) pintarVigiliaCodigo(v vigiliaCodigo) {
	que := p.tr("líneas ") + strconv.Itoa(v.FromLine) + "-" + strconv.Itoa(v.ToLine)
	if v.Symbol != "" {
		que = linea(v.Symbol)
	}
	if v.WithUsers {
		que += p.tr(" (dice quién la usa)")
	}
	if v.WholeFile {
		que += p.tr(" (avisa todo el archivo: no se pudo seguir)")
	}
	p.di("%s", partes(v.ID, linea(v.Path), que))
}

func (p *peticion) vigilarCodigo() error {
	ruta, err := p.proyecto(0)
	if err != nil {
		return err
	}
	ruta += "/code-watch"
	if id := p.valores["quitar"]; id != "" {
		return hecho(p, http.MethodDelete, ruta+"/"+url.PathEscape(id), nil, nil, func(struct{}) { p.di("Ya no lo sigues.") })
	}
	if len(p.args) < 2 {
		return leer(p, ruta, nil, func(d struct {
			Watches []vigiliaCodigo `json:"watches"`
		}) {
			if len(d.Watches) == 0 {
				p.di("No sigues funciones ni líneas.")
			}
			for _, v := range d.Watches {
				p.pintarVigiliaCodigo(v)
			}
		})
	}
	cuerpo := map[string]any{"path": p.args[1], "symbol": p.valores["funcion"], "with_users": p.marcas["usos"]}
	if tramo := strings.TrimSpace(p.valores["lineas"]); tramo != "" {
		a, b, hay := strings.Cut(tramo, "-")
		if !hay {
			b = a
		}
		desde, errA := strconv.Atoi(a)
		hasta, errB := strconv.Atoi(b)
		if errA != nil || errB != nil || desde < 1 || hasta < desde {
			return fallo(salidaUso, "--lineas se escribe como 10 o 10-30.")
		}
		cuerpo["from_line"], cuerpo["to_line"] = desde, hasta
	} else if p.valores["funcion"] == "" {
		return fallo(salidaUso, "Di --funcion NOMBRE o --lineas 10-30.")
	}
	return hecho(p, http.MethodPost, ruta, nil, cuerpo, p.pintarVigiliaCodigo)
}
