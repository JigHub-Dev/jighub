package terminal

import (
	"net/url"
	"strconv"
	"strings"
)

// versionSiguiente es «version siguiente»: el número que se propone. No crea nada.
func (p *peticion) versionSiguiente() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q := url.Values{}
	if t := p.valores["tronco"]; t != "" {
		q.Set("trunk", t)
	}
	if c := p.valores["cambio"]; c != "" {
		n, err := numero(strings.TrimPrefix(c, "@"), "--cambio")
		if err != nil {
			return err
		}
		q.Set("tx", strconv.FormatUint(n, 10))
	}
	return leer(p, base+"/next-release", q, func(v struct {
		Tag      string `json:"tag"`
		Why      string `json:"why"`
		Deciding []struct {
			Tx       uint64   `json:"tx"`
			Trunk    string   `json:"trunk"`
			Proposal int      `json:"proposal"`
			Title    string   `json:"title"`
			Labels   []string `json:"labels"`
		} `json:"deciding"`
		DecidingTotal int      `json:"deciding_total"`
		Warnings      []string `json:"warnings"`
	}) {
		if v.Tag != "" {
			p.di("%s", linea(v.Tag))
		}
		p.di("%s", linea(v.Why))
		for _, w := range v.Warnings {
			p.di("Aviso: %s", linea(w))
		}
		if len(v.Deciding) == 0 {
			return
		}
		p.di("Lo deciden %d cambios:", v.DecidingTotal)
		for _, c := range v.Deciding {
			ref := "@" + strconv.FormatUint(c.Tx, 10)
			if c.Trunk != "" {
				ref = linea(c.Trunk) + ref
			}
			if c.Proposal > 0 {
				ref += " (propuesta #" + strconv.Itoa(c.Proposal) + ")"
			}
			etiquetas := ""
			if len(c.Labels) > 0 {
				etiquetas = " [" + linea(strings.Join(c.Labels, ", ")) + "]"
			}
			p.di("  %s %s%s", ref, linea(c.Title), etiquetas)
		}
	})
}
