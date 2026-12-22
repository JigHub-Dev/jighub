package terminal

import (
	"net/url"
	"strconv"
	"strings"
)

// Los proyectos que puedes ver y la búsqueda en el código de todos ellos.

func (p *peticion) proyectos() error {
	q, err := p.pagina()
	if err != nil {
		return err
	}
	type proyecto struct {
		Org         string `json:"org"`
		Slug        string `json:"slug"`
		Description string `json:"description"`
		Visibility  string `json:"visibility"`
		Role        string `json:"role"`
	}
	return lista(p, "/api/v1/projects", q, "No ves ningún proyecto.", func(x proyecto) {
		p.di("%s", partes(linea(x.Org)+"/"+linea(x.Slug), linea(x.Visibility), linea(x.Role), linea(x.Description)))
	})
}

func (p *peticion) buscar() error {
	q := url.Values{"q": {p.args[0]}}
	for marca, nombre := range map[string]string{"regex": "regex", "mayusculas": "case", "palabra": "word"} {
		if p.marcas[marca] {
			q.Set(nombre, "true")
		}
	}
	if v := p.valores["despues"]; v != "" {
		q.Set("after", v)
	}
	type renglon struct {
		Line  int    `json:"line"`
		Text  string `json:"text"`
		Match bool   `json:"match"`
	}
	return leer(p, "/api/v1/search/code", q, func(x struct {
		Projects []struct {
			Org     string `json:"org"`
			Project string `json:"project"`
			Tx      uint64 `json:"tx"`
			Files   []struct {
				Path  string    `json:"path"`
				Lines []renglon `json:"lines"`
				Last  *struct {
					Tx     uint64 `json:"tx"`
					Agent  string `json:"agent"`
					Motive string `json:"motive"`
				} `json:"last"`
			} `json:"files"`
			MoreFiles int `json:"more_files"`
		} `json:"projects"`
		Unsearched []struct {
			Org     string `json:"org"`
			Project string `json:"project"`
		} `json:"unsearched"`
		Matches int    `json:"matches"`
		Next    string `json:"next"`
	}) {
		for _, pr := range x.Projects {
			donde := linea(pr.Org) + "/" + linea(pr.Project)
			p.di("%s (@%d)", donde, pr.Tx)
			for _, f := range pr.Files {
				if u := f.Last; u != nil {
					p.di("  %s  %s", linea(f.Path), partes("último: @"+n10(u.Tx), linea(u.Agent), linea(u.Motive)))
				}
				for _, l := range f.Lines {
					if l.Match {
						p.di("  %s:%d: %s", linea(f.Path), l.Line, linea(strings.TrimSpace(l.Text)))
					}
				}
			}
			if pr.MoreFiles > 0 {
				p.di("  y %s archivos más", strconv.Itoa(pr.MoreFiles))
			}
		}
		if x.Matches == 0 {
			p.di("Nada coincide en lo que se miró.")
		}
		if len(x.Unsearched) > 0 {
			p.di("Sin mirar: %d proyectos.", len(x.Unsearched))
		}
		if x.Next != "" {
			p.di("Para seguir: --despues %s", linea(x.Next))
		}
	})
}
