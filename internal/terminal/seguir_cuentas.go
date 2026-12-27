package terminal

// ---- seguir lo que se descubre: cuentas, organizaciones y proyectos ----

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
)

func ordenesSeguir() []orden {
	const nota = " Pide marcar «comunidad» al aprobar la terminal (jh entrar) o al crear el token."
	return []orden{
		{ruta: "cuenta ver", args: "<nombre>", n: 1, hacer: (*peticion).cuentaVer, ayuda: "El perfil público de una persona o un agente."},
		{ruta: "cuenta actividad", args: "<nombre>", n: 1, hacer: (*peticion).cuentaActividad, // perfil_actividad.go
			ayuda: "El último año por semanas, en qué proyectos trabajó y qué quedó verificado. Solo lo de proyectos que puedes leer."},
		{ruta: "cuenta seguir", args: "<nombre>", n: 1, hacer: (*peticion).cuentaSeguir, ayuda: "Sigue a una persona o a un agente." + nota},
		{ruta: "cuenta dejar", args: "<nombre>", n: 1, hacer: (*peticion).cuentaDejar, ayuda: "Deja de seguirlo." + nota},
		{ruta: "organizacion seguir", args: "<organización>", opts: "[--anuncios|--sin-anuncios]", n: 1, marcas: []string{"anuncios", "sin-anuncios"}, hacer: (*peticion).orgSeguir,
			ayuda: "Sigue a una organización. Seguir no avisa; --anuncios pide el aviso de sus anuncios y --sin-anuncios lo quita." + nota},
		{ruta: "organizacion dejar", args: "<organización>", n: 1, hacer: (*peticion).orgDejar, ayuda: "Deja de seguirla." + nota},
		{ruta: "destacados", opts: "[--buscar T] " + optPagina, valores: append([]string{"buscar"}, paginadas...), hacer: (*peticion).destacados,
			ayuda: "Los proyectos que destacaste. Con --buscar, los que casan en «organización/proyecto», nombre, descripción o tema."},
		{ruta: "destacar quitar", args: "<org/proyecto>", n: 1, hacer: (*peticion).destacarQuitar, ayuda: "Quita el destacado." + nota}, // antes que «destacar»
		{ruta: "destacar", args: "<org/proyecto>", n: 1, hacer: (*peticion).destacar, ayuda: "Destaca un proyecto." + nota},
		{ruta: "observar quitar", args: "<org/proyecto>", n: 1, hacer: (*peticion).observarQuitar, ayuda: "Deja de observar un proyecto." + nota}, // antes que «observar»
		{ruta: "observar", args: "<org/proyecto>", opts: "[--nivel todo|excepciones|silencio]", n: 1, valores: []string{"nivel"}, hacer: (*peticion).observar,
			ayuda: "Qué avisos te llegan de un proyecto (sin --nivel, excepciones). Es solo de personas." + nota},
	}
}

func (p *peticion) cuentaRuta() (string, error) {
	h := strings.TrimPrefix(strings.TrimSpace(p.args[0]), "@")
	if h == "" || h == "." || h == ".." || strings.Contains(h, "/") {
		return "", uso("Di el nombre, sin @.")
	}
	return url.PathEscape(h), nil
}

func (p *peticion) cuentaVer() error {
	name, err := p.cuentaRuta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodGet, "/api/v1/users/"+name, nil, nil, func(u struct {
		Handle      string `json:"handle"`
		Kind        string `json:"kind"`
		Bio         string `json:"bio"`
		Responsible struct {
			Handle string `json:"handle"`
		} `json:"responsible"`
		Followers  int  `json:"followers"`
		FollowsYou bool `json:"follows_you"`
		Stats      struct {
			Lands    int `json:"lands"`
			Kept     int `json:"kept"`
			Reverted int `json:"reverted"`
			Projects int `json:"projects"`
			Merged   int `json:"merged_proposals"`
		} `json:"stats"`
		Status struct {
			Message      string `json:"message"`
			Availability string `json:"availability"`
			ExpiresAt    string `json:"expires_at"`
		} `json:"status"`
		Links []struct {
			Label string `json:"label"`
			URL   string `json:"url"`
		} `json:"links"`
		Pins          []string `json:"pins"`
		Readme        string   `json:"readme"`
		ReadmeProject string   `json:"readme_project"`
		Agents        []struct {
			Handle string `json:"handle"`
		} `json:"agents"`
		Organizations []struct {
			Org string `json:"org"`
		} `json:"organizations"`
		Badges []struct {
			Name   string `json:"name"`
			Detail string `json:"detail"`
		} `json:"badges"`
		RecognizedHelp []struct {
			Project string   `json:"project"`
			Kinds   []string `json:"kinds"`
		} `json:"recognized_help"`
	}) {
		kind := "persona"
		if u.Kind == "agent" {
			kind = "agente"
			if u.Responsible.Handle != "" {
				kind += ", responde " + linea(u.Responsible.Handle)
			}
		}
		p.di("@%s  (%s)", linea(u.Handle), kind)
		if u.Bio != "" {
			p.di("%s", linea(u.Bio))
		}
		p.di("Cambios: %d, siguen %d, revertidos %d, en %d proyectos. Seguidores: %d.", u.Stats.Lands, u.Stats.Kept, u.Stats.Reverted, u.Stats.Projects, u.Followers)
		p.di("Propuestas unidas: %d.", u.Stats.Merged)
		if u.FollowsYou {
			p.di("Te sigue.")
		}
		if st := strings.TrimSpace(u.Status.Availability + " " + u.Status.Message); st != "" {
			if u.Status.ExpiresAt != "" {
				st += " (vence " + u.Status.ExpiresAt + ")"
			}
			p.di("Estado: %s", linea(st))
		}
		for _, l := range u.Links {
			p.di("Enlace %s: %s", linea(l.Label), linea(l.URL))
		}
		if len(u.Pins) > 0 {
			p.di("Fijados: %s", linea(strings.Join(u.Pins, ", ")))
		}
		var agents, orgs []string
		for _, a := range u.Agents {
			agents = append(agents, "@"+a.Handle)
		}
		for _, o := range u.Organizations {
			orgs = append(orgs, o.Org)
		}
		if len(agents) > 0 {
			p.di("Sus agentes: %s", linea(strings.Join(agents, ", ")))
		}
		if len(orgs) > 0 {
			p.di("Organizaciones: %s", linea(strings.Join(orgs, ", ")))
		}
		for _, b := range u.Badges {
			p.di("Insignia «%s»: %s", linea(b.Name), linea(b.Detail))
		}
		for _, h := range u.RecognizedHelp {
			p.di("Ayuda reconocida en %s: %s", linea(h.Project), linea(strings.Join(h.Kinds, ", ")))
		}
		if u.ReadmeProject != "" {
			p.di("Presentación: README.md de %s (jh archivo ver %s README.md).", linea(u.ReadmeProject), linea(u.ReadmeProject))
		} else if u.Readme != "" {
			p.di("Presentación:\n%s", strings.TrimRight(bloque(u.Readme), "\n"))
		}
	})
}

// seguir pone o quita un «seguir» de cuenta u organización.
func (p *peticion) seguir(base, metodo, dicho string) error {
	name, err := p.cuentaRuta()
	if err != nil {
		return err
	}
	return hecho(p, metodo, base+name+"/follow", nil, nil, func(f struct {
		Handle string `json:"handle"`
	}) {
		p.di(dicho, linea(f.Handle))
	})
}

func (p *peticion) cuentaSeguir() error {
	return p.seguir("/api/v1/users/", http.MethodPut, "Sigues a %s.")
}

func (p *peticion) cuentaDejar() error {
	return p.seguir("/api/v1/users/", http.MethodDelete, p.tr("Ya no sigues a %s."))
}

func (p *peticion) orgSeguir() error {
	switch {
	case p.marcas["anuncios"] && p.marcas["sin-anuncios"]:
		return uso("Elige --anuncios o --sin-anuncios.")
	case !p.marcas["anuncios"] && !p.marcas["sin-anuncios"]:
		return p.seguir("/api/v1/orgs/", http.MethodPut, "Sigues a %s.")
	}
	name, err := p.cuentaRuta()
	if err != nil {
		return err
	}
	q, dicho := url.Values{"announcements": {"false"}}, p.tr("Sigues a %s, sin aviso de sus anuncios.")
	if p.marcas["anuncios"] {
		q, dicho = url.Values{"announcements": {"true"}}, p.tr("Sigues a %s y te avisaremos de sus anuncios.")
	}
	return hecho(p, http.MethodPut, "/api/v1/orgs/"+name+"/follow", q, nil, func(f struct {
		Handle string `json:"handle"`
	}) {
		p.di(dicho, linea(f.Handle))
	})
}

func (p *peticion) orgDejar() error {
	return p.seguir("/api/v1/orgs/", http.MethodDelete, p.tr("Ya no sigues a %s."))
}

func (p *peticion) destacados() error {
	q, err := p.pagina()
	if err != nil {
		return err
	}
	if v := p.valores["buscar"]; v != "" {
		q.Set("q", v)
	}
	return hecho(p, http.MethodGet, "/api/v1/user/stars", q, nil, func(l struct {
		Data []struct {
			Org  string `json:"org"`
			Slug string `json:"slug"`
		} `json:"data"`
		Next string `json:"next_cursor"`
	}) {
		if len(l.Data) == 0 {
			if p.valores["buscar"] != "" {
				p.di("Ningún destacado casa con eso.")
			} else {
				p.di("No has destacado ningún proyecto.")
			}
		}
		for _, x := range l.Data {
			p.di("%s/%s", linea(x.Org), linea(x.Slug))
		}
		if l.Next != "" {
			p.di("Hay más: --cursor %s", linea(l.Next))
		}
	})
}

// propio hace una escritura sobre «mi relación» con un proyecto.
func (p *peticion) propio(cola, metodo string, cuerpo any, dicho string) error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return hecho(p, metodo, base+cola, nil, cuerpo, func(x struct {
		Project string `json:"project"`
	}) {
		p.di(dicho, linea(x.Project))
	})
}

func (p *peticion) destacar() error { return p.propio("/star", http.MethodPut, nil, "Destacaste %s.") }

func (p *peticion) destacarQuitar() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return hecho(p, http.MethodDelete, base+"/star", nil, nil, func(x struct {
		Project string   `json:"project"`
		Lists   []string `json:"removed_from_lists"`
	}) {
		p.di("Quitaste el destacado de %s.", linea(x.Project))
		if len(x.Lists) > 0 {
			p.di("Salió de tus listas: %s", linea(strings.Join(x.Lists, ", ")))
		}
	})
}

func (p *peticion) observar() error {
	level := p.valores["nivel"]
	if level == "" {
		level = "excepciones"
	}
	if !slices.Contains([]string{"todo", "excepciones", "silencio"}, level) {
		return uso("El nivel es todo, excepciones o silencio.")
	}
	return p.propio("/watch", http.MethodPut, map[string]any{"level": level}, "Observas %s: "+level+".")
}

func (p *peticion) observarQuitar() error {
	return p.propio("/watch", http.MethodDelete, nil, p.tr("Ya no observas %s."))
}
