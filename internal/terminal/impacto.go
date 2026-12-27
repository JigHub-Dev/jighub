package terminal

// «jh afectados»: quién usa en otros proyectos lo que un @N o una propuesta quita, mueve o cambia. Es GET /api/v1/search/impact.

import (
	"net/url"
	"strconv"
	"strings"
)

func (p *peticion) afectados() error {
	if _, err := p.proyecto(0); err != nil {
		return err
	}
	q := url.Values{"project": {p.args[0]}}
	cambio, conCambio := p.valores["cambio"]
	propuesta, conPropuesta := p.valores["propuesta"]
	switch {
	case conCambio == conPropuesta:
		return uso("Di --cambio @N o --propuesta N, uno de los dos.")
	case conCambio:
		n, err := numero(strings.TrimPrefix(cambio, "@"), "--cambio")
		if err != nil {
			return err
		}
		q.Set("change", n10(n))
	default:
		n, err := numero(strings.TrimPrefix(propuesta, "#"), "--propuesta")
		if err != nil {
			return err
		}
		q.Set("proposal", n10(n))
	}
	for opcion, campo := range map[string]string{"org": "org", "en": "in", "despues": "after"} {
		if v := p.valores[opcion]; v != "" {
			q.Set(campo, v)
		}
	}
	return p.verAfectados(q)
}

const rutaAfectados = "/api/v1/search/impact"

// verAfectados pinta lo que contesta la API a q. Lo usan «afectados» y «propuesta ver --afectados».
func (p *peticion) verAfectados(q url.Values) error {
	return leer(p, rutaAfectados, q, func(x struct {
		Note    string `json:"note"`
		Symbols []struct {
			simboloJSON
			What     string `json:"what"`
			NewSig   string `json:"new_sig"`
			MovedTo  string `json:"moved_to"`
			Projects []struct {
				Org     string `json:"org"`
				Project string `json:"project"`
				Tx      uint64 `json:"tx"`
				Files   []struct {
					Path      string       `json:"path"`
					Certainty string       `json:"certainty"`
					Why       []string     `json:"why"`
					Lines     []lineaDeUso `json:"lines"`
					Count     int          `json:"count"`
				} `json:"files"`
				MoreFiles int `json:"more_files"`
			} `json:"projects"`
		} `json:"symbols"`
		Over       int `json:"over"`
		Omitted    int `json:"omitted"`
		Unsearched []struct {
			Org     string `json:"org"`
			Project string `json:"project"`
			Reason  string `json:"reason"`
		} `json:"unsearched"`
		Searched int    `json:"searched"`
		Stopped  string `json:"stopped"`
		Next     string `json:"next"`
	}) {
		if x.Note != "" {
			p.di("No se buscó. %s", linea(x.Note))
			return
		}
		usadas := 0
		for _, s := range x.Symbols {
			if len(s.Projects) > 0 {
				usadas++
			}
		}
		p.di("%d de las %d definiciones tocadas se usan fuera (%d proyectos mirados).", usadas, len(x.Symbols), x.Searched)
		que := map[string]string{"removed": "quitada", "moved": "movida", "signature": p.tr("cambia de firma"), "changed": p.tr("cambiada por dentro")}
		for _, s := range x.Symbols {
			p.di("\n%s", partes(linea(s.Path)+":"+strconv.Itoa(s.Line), linea(s.Kind), s.nombre(), que[s.What]))
			if s.NewSig != "" {
				p.di("  antes: %s\n  ahora: %s", linea(s.Sig), linea(s.NewSig))
			}
			if s.MovedTo != "" {
				p.di("  ahora en %s", linea(s.MovedTo))
			}
			if len(s.Projects) == 0 {
				p.di("  sin usos fuera")
			}
			for _, pr := range s.Projects {
				p.di("  %s/%s @%d", linea(pr.Org), linea(pr.Project), pr.Tx)
				for _, f := range pr.Files {
					certeza := "seguro"
					if f.Certainty != "sure" {
						certeza = "posible (" + linea(strings.Join(f.Why, "; ")) + ")"
					}
					p.di("    %s: %d uso(s), %s", linea(f.Path), f.Count, certeza)
					for _, l := range f.Lines {
						p.di("      %d: %s", l.Line, linea(l.Text))
					}
				}
				if pr.MoreFiles > 0 {
					p.di("    (%d archivos más con usos)", pr.MoreFiles)
				}
			}
		}
		if x.Over > 0 {
			p.di("\nToca %d definiciones más que no se buscaron.", x.Over)
		}
		if x.Omitted > 0 {
			p.di("%d archivos del cambio no se compararon.", x.Omitted)
		}
		if len(x.Unsearched) > 0 {
			p.di("\nSin mirar:")
			for _, u := range x.Unsearched {
				p.di("  %s/%s: %s", linea(u.Org), linea(u.Project), linea(u.Reason))
			}
		}
		if x.Stopped != "" {
			p.di("No se llegó a todos los proyectos (%s).", linea(x.Stopped))
		}
		if x.Next != "" {
			p.di("Quedan proyectos: --despues %s", linea(x.Next))
		}
	})
}
