package terminal

import (
	"net/url"
	"strings"
	"time"

	"jighub/internal/declarado"
)

// versionTrae es «version ver» con --cambios o --desde: qué trae la versión de ruta.
func (p *peticion) versionTrae(ruta, desde string) error {
	q := url.Values{}
	if desde != "" {
		q.Set("since", desde)
	}
	type ref struct {
		Number int    `json:"number"`
		Title  string `json:"title"`
	}
	// de un cambio subido con jig se dicen además quién y cuándo lo hizo en el origen
	type subido struct {
		Agent     string    `json:"agent"`
		CreatedAt time.Time `json:"created_at"`
		declarado.Campos
	}
	marca := func(s subido) string {
		if s.Estado != "declared" {
			return ""
		}
		return "  " + partes(linea(s.Agent), fecha(s.CreatedAt), strings.TrimSpace(s.Marcas()))
	}
	return leer(p, ruta+"/changes", q, func(v struct {
		Tag       string `json:"tag"`
		Since     string `json:"since"`
		Total     int    `json:"total"`
		Reverted  int    `json:"reverted"`
		Truncated bool   `json:"truncated"`
		Changes   []struct {
			Tx       uint64 `json:"tx"`
			Trunk    string `json:"trunk"`
			Motive   string `json:"motive"`
			Reverted bool   `json:"reverted"`
			subido
		} `json:"changes"`
		Undone []struct {
			Tx            uint64 `json:"tx"`
			Trunk         string `json:"trunk"`
			Motive        string `json:"motive"`
			UndoneBy      uint64 `json:"undone_by"`
			UndoneByTrunk string `json:"undone_by_trunk"`
			subido
		} `json:"undone"`
		Proposals []ref  `json:"proposals"`
		Issues    []ref  `json:"issues"`
		URL       string `json:"url"`
		Upgrade   struct {
			Text string `json:"text"`
		} `json:"upgrade"`
	}) {
		desde := p.tr("el principio")
		if v.Since != "" {
			desde = linea(v.Since)
		}
		p.di("%s trae desde %s: %d cambios (%d revertidos).", linea(v.Tag), desde, v.Total, v.Reverted)
		for _, x := range v.Proposals {
			p.di("propuesta #%d %s", x.Number, linea(x.Title))
		}
		for _, x := range v.Issues {
			p.di("issue #%d %s", x.Number, linea(x.Title))
		}
		for _, c := range v.Changes {
			en, fuera := "@"+n10(c.Tx), ""
			if c.Trunk != "" {
				en = linea(c.Trunk) + en
			}
			if c.Reverted {
				fuera = " (revertido)"
			}
			p.di("%s %s%s%s", en, p.motivoCorto(c.Motive), fuera, marca(c.subido))
		}
		if len(v.Undone) > 0 {
			p.di("Deshecho antes de esta versión (no está en ella):")
		}
		ref := func(tronco string, tx uint64) string {
			if tronco != "" {
				return linea(tronco) + "@" + n10(tx)
			}
			return "@" + n10(tx)
		}
		for _, c := range v.Undone {
			p.di("%s %s (deshecho en %s)%s", ref(c.Trunk, c.Tx), p.motivoCorto(c.Motive), ref(c.UndoneByTrunk, c.UndoneBy), marca(c.subido))
		}
		if v.Upgrade.Text != "" {
			p.cuerpo(v.Upgrade.Text)
		}
		if v.Truncated {
			p.di("Hay más cambios de los que se cuentan.")
		}
		p.di("%s", linea(v.URL))
	})
}
