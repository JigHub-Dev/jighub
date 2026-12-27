package terminal

import (
	"net/url"
	"strings"
)

// ---- equipos de la organización ----

type equipo struct {
	Slug        string   `json:"slug"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Parent      string   `json:"parent"`
	Members     int      `json:"members"`
	Subteams    []string `json:"subteams"`
	People      []struct {
		Handle     string `json:"handle"`
		Kind       string `json:"kind"`
		Maintainer bool   `json:"maintainer"`
	} `json:"people"`
	Projects []struct {
		Project string `json:"project"`
		Role    string `json:"role"`
		From    string `json:"from"`
	} `json:"projects"`
	ReviewAssignment struct {
		Method string `json:"method"`
		Count  int    `json:"count"`
	} `json:"review_assignment"`
	URL string `json:"url"` // solo al crearlo
}

// rutaEquipos es la de los equipos de la organización del primer argumento.
func (p *peticion) rutaEquipos() (string, error) {
	org := p.args[0]
	if org == "" || org == "." || org == ".." || strings.ContainsAny(org, "/?#%") {
		return "", uso("La organización se escribe con su nombre corto.")
	}
	return "/api/v1/orgs/" + url.PathEscape(org) + "/teams", nil
}

func (p *peticion) equipos() error {
	ruta, err := p.rutaEquipos()
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	vacio := p.tr("La organización no tiene equipos.")
	if v := strings.TrimPrefix(p.valores["de"], "@"); v != "" {
		q.Set("member", v)
		vacio = p.tr("No está en ningún equipo.")
	}
	if p.marcas["mios"] {
		q.Set("member", "@me")
		vacio = p.tr("No estás en ningún equipo.")
	}
	return lista(p, ruta, q, vacio, func(x equipo) {
		dentro := ""
		if x.Parent != "" {
			dentro = p.tr("  dentro de ") + linea(x.Parent)
		}
		cuantos := "%s/%s  %d miembros%s  %s"
		if x.Members == 1 {
			cuantos = "%s/%s  %d miembro%s  %s"
		}
		p.di(cuantos, linea(p.args[0]), linea(x.Slug), x.Members, dentro, linea(x.Name))
	})
}

func (p *peticion) equipoVer() error {
	ruta, err := p.rutaEquipos()
	if err != nil {
		return err
	}
	slug := p.args[1]
	if slug == "" || slug == "." || slug == ".." || strings.ContainsAny(slug, "/?#%") {
		return uso("El equipo se escribe con su nombre corto.")
	}
	return leer(p, ruta+"/"+url.PathEscape(slug), nil, func(x equipo) {
		p.di("%s/%s  %s", linea(p.args[0]), linea(x.Slug), linea(x.Name))
		if x.Description != "" {
			p.di("%s", linea(x.Description))
		}
		if rv := x.ReviewAssignment; rv.Method == "turno" || rv.Method == "carga" {
			p.di("Reparto de revisiones: por %s, a %d.", rv.Method, rv.Count)
		}
		for _, m := range x.People {
			papel := ""
			if m.Maintainer {
				papel = p.tr(", mantiene el equipo")
			}
			p.di("  @%s (%s%s)", linea(m.Handle), linea(m.Kind), papel)
		}
		for _, s := range x.Subteams {
			p.di("  subequipo %s", linea(s))
		}
		for _, r := range x.Projects {
			heredado := ""
			if r.From != "" {
				heredado = p.tr(", heredado de ") + linea(r.From)
			}
			p.di("  llega a %s/%s (%s%s)", linea(p.args[0]), linea(r.Project), p.enClaroRol(r.Role), heredado)
		}
	})
}
