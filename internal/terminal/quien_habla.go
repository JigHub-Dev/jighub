package terminal

// jh quien-habla: qué conversaciones abiertas enlazan líneas de un archivo (internal/api/enlaces_lineas.go).

import (
	"net/url"
	"strconv"
)

func (p *peticion) quienHabla() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	p.tramoDeLaRuta()
	q := url.Values{"path": {p.args[1]}}
	p.troncoLeido(q)
	if err := p.refCambio(q); err != nil {
		return err
	}
	if v := p.valores["lineas"]; v != "" {
		q.Set("lines", v)
	}
	kinds := map[string]string{"issue": "issue", "proposal": "propuesta", "discussion": p.tr("discusión"), "change": p.tr("sin resolver en")}
	return leer(p, base+"/line-mentions", q, func(x struct {
		Tx       uint64 `json:"tx"`
		More     bool   `json:"more"`
		Mentions []struct {
			Kind        string `json:"kind"`
			FormerPath  string `json:"former_path"`
			Number      int    `json:"number"`
			Title       string `json:"title"`
			Author      string `json:"author"`
			From        int    `json:"from"`
			To          int    `json:"to"`
			CurrentFrom int    `json:"current_from"`
			CurrentTo   int    `json:"current_to"`
			Gone        bool   `json:"gone"`
		} `json:"mentions"`
	}) {
		if len(x.Mentions) == 0 {
			p.di("Ninguna conversación abierta enlaza esas líneas (en @%s). Solo cuentan los textos que las enlazan.", n10(x.Tx))
		}
		tramo := func(from, to int) string {
			if from == to {
				return strconv.Itoa(from)
			}
			return strconv.Itoa(from) + "-" + strconv.Itoa(to)
		}
		for _, m := range x.Mentions {
			where := p.tr("ya no están así")
			switch {
			case m.CurrentFrom > 0:
				where = p.tr("líneas ") + tramo(m.CurrentFrom, m.CurrentTo)
			case !m.Gone:
				where = p.tr("líneas ") + tramo(m.From, m.To) + p.tr(" de entonces")
			}
			if m.FormerPath != "" {
				where += p.tr(" (como ") + linea(m.FormerPath) + ")"
			}
			sign := " #"
			if m.Kind == "change" {
				sign = " @"
			}
			p.di("%s", partes(kinds[m.Kind]+sign+strconv.Itoa(m.Number), where, linea(m.Author), linea(m.Title)))
		}
		if x.More {
			p.di("Hay más textos que los que se miran: salen los escritos hace menos.")
		}
	})
}
