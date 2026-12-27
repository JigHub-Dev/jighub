package terminal

// Reportes de seguridad en privado y sus avisos. Publicar o retirar un aviso y borrar un reporte se hacen en la web.

import (
	"net/http"
	"strings"
	"time"
)

const argsReporte = "<org/proyecto> <id>"

func ordenesReportes() []orden {
	return []orden{
		{ruta: "reportes-seguridad", args: argsProyecto, opts: optPagina, n: 1, valores: paginadas, hacer: (*peticion).reportes,
			ayuda: "Los avisos de seguridad publicados y, con un token de reportes, los tuyos (si mantienes, todos)."},
		{ruta: "reporte-seguridad ver", args: argsReporte, n: 2, hacer: (*peticion).reporteVer, ayuda: "Un reporte de seguridad con su conversación."},
		{ruta: "reporte-seguridad crear", args: argsProyecto, opts: "--titulo T --afecta QUE (--texto T | --texto-de ARCHIVO) [--sin-credito]", n: 1,
			valores: []string{"titulo", "afecta", "texto", "texto-de"}, marcas: []string{"sin-credito"}, hacer: (*peticion).reporteCrear,
			ayuda: "Reporta un fallo en privado a quien mantiene el proyecto. Solo personas."},
		{ruta: "reporte-seguridad responder", args: argsReporte, opts: "(--texto T | --texto-de ARCHIVO)", n: 2, valores: []string{"texto", "texto-de"},
			hacer: (*peticion).reporteResponder, ayuda: "Escribe en un reporte de seguridad."},
		{ruta: "reporte-seguridad estado", args: argsReporte + " <aceptado|descartado|abierto>", opts: "[--motivo T] [--spam]", n: 3, valores: []string{"motivo"}, marcas: []string{"spam"},
			hacer: (*peticion).reporteEstado, ayuda: "Acepta, descarta (con --motivo) o vuelve a abrir un reporte. Solo quien mantiene el proyecto.\nCon descartado y --spam cuenta en los cupos de quien lo envió (solo una persona); reabrirlo lo deshace."},
	}
}

type reporteJSON struct {
	ID        string     `json:"id"`
	Title     string     `json:"title"`
	State     string     `json:"state"`
	StateNote string     `json:"state_note"`
	Reporter  string     `json:"reporter"`
	Affected  string     `json:"affected"`
	Body      string     `json:"body"`
	Published *time.Time `json:"published_at"`
	Messages  []struct {
		Author     string    `json:"author"`
		Body       string    `json:"body"`
		At         time.Time `json:"created_at"`
		Maintainer bool      `json:"maintainer"`
	} `json:"messages"`
}

func (p *peticion) reporteLinea(r reporteJSON) {
	p.di("%s", partes(p.enClaro(r.State), linea(r.Title), linea(r.Reporter), "id "+linea(r.ID)))
}

func (p *peticion) rutaReportes() (string, error) {
	base, err := p.proyecto(0)
	return base + "/security-reports", err
}

func (p *peticion) rutaReporte(resto string) (string, error) {
	base, err := p.rutaReportes()
	if err != nil {
		return "", err
	}
	id, err := p.idArg(1)
	return base + "/" + id + resto, err
}

func (p *peticion) reportes() error {
	ruta, err := p.rutaReportes()
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	return lista(p, ruta, q, "No hay reportes ni avisos que puedas ver.", p.reporteLinea)
}

func (p *peticion) reporteVer() error {
	ruta, err := p.rutaReporte("")
	if err != nil {
		return err
	}
	return leer(p, ruta, nil, func(r reporteJSON) {
		p.reporteLinea(r)
		if r.Affected != "" {
			p.di("Afecta a: %s", linea(r.Affected))
		}
		if r.StateNote != "" {
			p.di("Motivo: %s", linea(r.StateNote))
		}
		p.cuerpo(r.Body)
		for _, m := range r.Messages {
			quien := linea(m.Author)
			if m.Maintainer {
				quien += " (mantiene)"
			}
			p.di("%s", partes(quien, fecha(m.At)))
			p.cuerpo(m.Body)
		}
	})
}

func (p *peticion) reporteCrear() error {
	ruta, err := p.rutaReportes()
	if err != nil {
		return err
	}
	titulo, afecta := strings.TrimSpace(p.valores["titulo"]), strings.TrimSpace(p.valores["afecta"])
	if titulo == "" || afecta == "" {
		return uso("Faltan --titulo y --afecta.")
	}
	texto, err := p.texto("texto", true)
	if err != nil {
		return err
	}
	cuerpo := map[string]any{"title": titulo, "affected": afecta, "body": texto, "credit": !p.marcas["sin-credito"]}
	return hecho(p, http.MethodPost, ruta, nil, cuerpo, p.reporteLinea)
}

func (p *peticion) reporteResponder() error {
	ruta, err := p.rutaReporte("/messages")
	if err != nil {
		return err
	}
	texto, err := p.texto("texto", true)
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPost, ruta, nil, map[string]any{"body": texto}, func(struct{}) { p.di("Escrito.") })
}

func (p *peticion) reporteEstado() error {
	ruta, err := p.rutaReporte("/state")
	if err != nil {
		return err
	}
	estado := p.args[2]
	if estado != "aceptado" && estado != "descartado" && estado != "abierto" {
		return uso("El estado es aceptado, descartado o abierto.")
	}
	motivo := strings.TrimSpace(p.valores["motivo"])
	if estado == "descartado" && motivo == "" {
		return uso("Para descartar di por qué con --motivo.")
	}
	cuerpo := map[string]any{"state": estado, "note": motivo}
	if p.marcas["spam"] {
		if estado != "descartado" {
			return uso("--spam solo va con «descartado».")
		}
		cuerpo["spam"] = true
	}
	return hecho(p, http.MethodPost, ruta, nil, cuerpo, func(struct{}) { p.di("Reporte %s.", estado) })
}
