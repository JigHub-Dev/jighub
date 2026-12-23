package terminal

// ---- temas: cuáles hay, cuáles se mueven y seguirlos ----

import (
	"net/http"
	"net/url"
	"strings"
)

func ordenesTemas() []orden {
	const nota = " Pide marcar «comunidad» al aprobar la terminal (jh entrar) o al crear el token."
	return []orden{
		{ruta: "temas seguidos", opts: optPagina, valores: paginadas, hacer: (*peticion).temasSeguidos, ayuda: "Los temas que sigues." + nota}, // antes que «temas»
		{ruta: "temas", opts: optPagina, valores: paginadas, hacer: (*peticion).temas, ayuda: "Temas de los proyectos públicos, primero los que se mueven en más organizaciones distintas."},
		{ruta: "tema seguir", args: "<tema>", n: 1, hacer: (*peticion).temaSeguir, ayuda: "Sigue un tema: sus proyectos públicos nuevos salen en tu Actividad." + nota},
		{ruta: "tema dejar", args: "<tema>", n: 1, hacer: (*peticion).temaDejar, ayuda: "Deja de seguir un tema." + nota},
	}
}

func (p *peticion) temas() error {
	q, err := p.pagina()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodGet, "/api/v1/topics", q, nil, func(l struct {
		Data []struct {
			Topic         string `json:"topic"`
			Projects      int    `json:"projects"`
			Organizations int    `json:"organizations"`
			Moving        int    `json:"moving"`
		} `json:"data"`
		Next string `json:"next_cursor"`
	}) {
		if len(l.Data) == 0 {
			p.di("Todavía no hay temas.")
		}
		for _, t := range l.Data {
			p.di("%s  (proyectos: %d, organizaciones: %d, en verde esta semana: %d)", linea(t.Topic), t.Projects, t.Organizations, t.Moving)
		}
		if l.Next != "" {
			p.di("Hay más: --cursor %s", linea(l.Next))
		}
	})
}

func (p *peticion) temasSeguidos() error {
	q, err := p.pagina()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodGet, "/api/v1/user/topics", q, nil, func(l struct {
		Data []struct {
			Topic string `json:"topic"`
		} `json:"data"`
		Next string `json:"next_cursor"`
	}) {
		if len(l.Data) == 0 {
			p.di("No sigues ningún tema.")
		}
		for _, t := range l.Data {
			p.di("%s", linea(t.Topic))
		}
		if l.Next != "" {
			p.di("Hay más: --cursor %s", linea(l.Next))
		}
	})
}

func (p *peticion) temaRuta() (string, error) {
	topic := strings.ToLower(strings.TrimSpace(p.args[0]))
	if topic == "" || topic == "." || topic == ".." {
		return "", uso("Di qué tema.")
	}
	return "/api/v1/user/topics/" + url.PathEscape(topic), nil
}

func (p *peticion) temaSeguir() error { return p.tema(http.MethodPut, "Sigues %s.") }

func (p *peticion) temaDejar() error { return p.tema(http.MethodDelete, "Ya no sigues %s.") }

func (p *peticion) tema(metodo, dicho string) error {
	ruta, err := p.temaRuta()
	if err != nil {
		return err
	}
	return hecho(p, metodo, ruta, nil, nil, func(t struct {
		Topic string `json:"topic"`
	}) {
		p.di(dicho, linea(t.Topic))
	})
}
