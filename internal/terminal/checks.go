package terminal

// Los checks de un @N: lo que reporta una CI o un agente. Lo decide todo /api/v1; reportar pide project.checks.

import (
	"net/http"
	"net/url"
	"strings"
	"time"

	"jighub/internal/terminalid"
)

func ordenesChecks() []orden {
	return []orden{
		{ruta: "checks", args: "<org/proyecto> <@N>", opts: optPagina, n: 2, valores: paginadas, hacer: (*peticion).checks,
			ayuda: "Las comprobaciones reportadas sobre un cambio: estado, resumen y quién las reportó."},
		{ruta: "check historial", args: "<org/proyecto> <@N> <nombre>", opts: optPagina, n: 3, valores: paginadas, hacer: (*peticion).checkHistorial,
			ayuda: "Los reportes guardados de un check, del primero al último."},
		{ruta: "check publicar", args: "<org/proyecto> <@N> <nombre> <pending|success|failure|error>", opts: "[--resumen T] [--url U]", n: 4, valores: []string{"resumen", "url"}, hacer: (*peticion).checkPublicar,
			ayuda: "Reporta el resultado de una comprobación sobre un cambio; con el mismo nombre actualiza el anterior. Pide project.checks, que se\nentra con un token (jh entrar --con-token)."},
	}
}

// checksRuta es la ruta de los checks del cambio que nombra el argumento 1.
func (p *peticion) checksRuta() (string, error) {
	base, err := p.proyecto(0)
	if err != nil {
		return "", err
	}
	tx, err := p.cambioArg(1)
	if err != nil {
		return "", err
	}
	return base + "/changes/" + tx + "/checks", nil
}

func (p *peticion) checks() error {
	ruta, err := p.checksRuta()
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	return lista(p, ruta, q, "No hay checks en ese cambio.", func(c struct {
		Name       string `json:"name"`
		State      string `json:"state"`
		Summary    string `json:"summary"`
		URL        string `json:"url"`
		ReportedBy struct {
			Handle string `json:"handle"`
		} `json:"reported_by"`
		UpdatedAt time.Time `json:"updated_at"`
	}) {
		p.di("%s", partes(linea(c.Name), p.enClaro(c.State), arroba(c.ReportedBy.Handle), fecha(c.UpdatedAt)))
		if d := partes(linea(c.Summary), linea(c.URL)); d != "" {
			p.di("  %s", d)
		}
	})
}

func (p *peticion) checkHistorial() error {
	ruta, err := p.checksRuta()
	if err != nil {
		return err
	}
	nombre := strings.TrimSpace(p.args[2])
	if nombre == "" || nombre == "." || nombre == ".." {
		return uso("Falta el nombre del check.")
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	return lista(p, ruta+"/"+url.PathEscape(nombre)+"/history", q, "Sin reportes.", func(e struct {
		State      string    `json:"state"`
		Summary    string    `json:"summary"`
		URL        string    `json:"url"`
		ReportedBy string    `json:"reported_by"`
		At         time.Time `json:"at"`
	}) {
		p.di("%s", partes(fecha(e.At), p.enClaro(e.State), arroba(e.ReportedBy), linea(e.Summary), linea(e.URL)))
	})
}

func (p *peticion) checkPublicar() error {
	ruta, err := p.checksRuta()
	if err != nil {
		return err
	}
	in := map[string]any{"name": p.args[2], "state": p.args[3], "summary": p.valores["resumen"], "url": p.valores["url"]}
	return hecho(p, http.MethodPost, ruta, nil, in, func(c struct {
		Name   string `json:"name"`
		State  string `json:"state"`
		WebURL string `json:"web_url"`
	}) {
		p.di("Reportado: %s  %s", linea(c.Name), p.enClaro(c.State))
		if c.WebURL != "" {
			p.di("%s", linea(c.WebURL))
			p.di("Todos los de ese cambio: %s checks %s %s", terminalid.Nombre, linea(p.args[0]), linea(p.args[1]))
		}
	})
}
