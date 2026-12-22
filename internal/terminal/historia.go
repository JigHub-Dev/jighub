package terminal

// Autoría e historia desde la terminal: quién añadió o quitó un texto, a quién preguntar por una ruta, por qué cambios pasaron
// unas líneas y qué cambios dicen algo.

import (
	"net/url"
	"strings"
)

func (p *peticion) quienPuso() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q := url.Values{"q": {p.args[1]}}
	if v := p.valores["ruta"]; v != "" {
		q.Set("path", v)
	}
	if v := p.valores["desde"]; v != "" {
		q.Set("ref", strings.TrimPrefix(v, "@"))
	}
	if p.marcas["regex"] {
		q.Set("regex", "true")
	}
	efectos := map[string]string{"added": "lo añadió", "removed": "lo quitó", "moved": "lo movió"}
	return leer(p, base+"/text-history", q, func(x struct {
		Changes []struct {
			Tx     uint64 `json:"tx"`
			Agent  string `json:"agent"`
			Motive string `json:"motive"`
			Effect string `json:"effect"`
			Files  []struct {
				Path string `json:"path"`
			} `json:"files"`
		} `json:"changes"`
		Why  string `json:"why"`
		Next *struct {
			Ref  uint64 `json:"ref"`
			Path string `json:"path"`
		} `json:"next"`
	}) {
		for _, c := range x.Changes {
			p.di("%s", partes("@"+n10(c.Tx), efectos[c.Effect], linea(c.Agent), linea(c.Motive)))
			for _, f := range c.Files {
				p.di("  %s", linea(f.Path))
			}
		}
		if x.Why != "" {
			p.di("%s", linea(x.Why))
		}
		if n := x.Next; n != nil {
			sigue := "--desde @" + n10(n.Ref)
			if n.Path != "" {
				sigue += " --ruta " + linea(n.Path)
			}
			if p.marcas["regex"] {
				sigue += " --regex"
			}
			p.di("Para seguir: %s", sigue)
		}
	})
}

func (p *peticion) autores() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return leer(p, base+"/path-authors", url.Values{"path": {p.args[1]}}, func(x struct {
		Authors []struct {
			Agent   string `json:"agent"`
			Person  string `json:"person"`
			Changes int    `json:"changes"`
			LastTx  uint64 `json:"last_tx"`
		} `json:"authors"`
		Looked int `json:"looked"`
	}) {
		for _, a := range x.Authors {
			quien := linea(a.Agent)
			if a.Person != "" && a.Person != a.Agent {
				quien += " (de " + linea(a.Person) + ")"
			}
			p.di("%s  %d cambios, el último @%s", quien, a.Changes, n10(a.LastTx))
		}
		if len(x.Authors) == 0 {
			p.di("Ningún cambio de principal tocó esa ruta.")
		}
	})
}

func (p *peticion) lineas() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q := url.Values{"path": {p.args[1]}, "lines": {p.args[2]}}
	if v := p.valores["desde"]; v != "" {
		q.Set("ref", strings.TrimPrefix(v, "@"))
	}
	return leer(p, base+"/line-history", q, func(x struct {
		Changes []struct {
			Tx     uint64 `json:"tx"`
			Agent  string `json:"agent"`
			Motive string `json:"motive"`
			Path   string `json:"path"`
			From   int    `json:"from"`
			To     int    `json:"to"`
			Rows   []struct {
				Kind string `json:"kind"`
				Text string `json:"text"`
			} `json:"rows"`
			MoreRows   int  `json:"more_rows"`
			FormatOnly bool `json:"format_only"`
		} `json:"changes"`
		Why  string `json:"why"`
		Next *struct {
			Ref   uint64 `json:"ref"`
			Path  string `json:"path"`
			Lines string `json:"lines"`
		} `json:"next"`
	}) {
		signos := map[string]string{"add": "+", "del": "-"}
		for _, c := range x.Changes {
			formato := ""
			if c.FormatOnly {
				formato = "(solo formato)"
			}
			p.di("%s", partes("@"+n10(c.Tx), linea(c.Agent), linea(c.Motive), formato))
			p.di("  %s:%d-%d", linea(c.Path), c.From, c.To)
			for _, r := range c.Rows {
				s := signos[r.Kind]
				if s == "" {
					s = " "
				}
				p.di("  |%s%s", s, limpiar(r.Text))
			}
			if c.MoreRows > 0 {
				p.di("  (%d filas más en el diff)", c.MoreRows)
			}
		}
		if x.Why != "" {
			p.di("%s", linea(x.Why))
		}
		if n := x.Next; n != nil {
			p.di("Para seguir: lineas %s %s %s --desde @%s", linea(p.args[0]), linea(n.Path), linea(n.Lines), n10(n.Ref))
		}
	})
}

func (p *peticion) buscarCambios() error {
	q := url.Values{"q": {p.args[0]}}
	if v := p.valores["despues"]; v != "" {
		q.Set("after", v)
	}
	return leer(p, "/api/v1/search/changes", q, func(x struct {
		Projects []struct {
			Org     string `json:"org"`
			Project string `json:"project"`
			Changes []struct {
				Tx      uint64 `json:"tx"`
				Agent   string `json:"agent"`
				Motive  string `json:"motive"`
				InNotes bool   `json:"in_notes"`
			} `json:"changes"`
			Older uint64 `json:"older"`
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
			p.di("%s", donde)
			for _, c := range pr.Changes {
				notas := ""
				if c.InNotes {
					notas = "(coincide en las notas)"
				}
				p.di("  %s", partes("@"+n10(c.Tx), linea(c.Agent), linea(c.Motive), notas))
			}
			if pr.Older > 0 {
				p.di("  Más antiguos: añade proyecto:%s antes:@%s a la consulta", donde, n10(pr.Older))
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
