package terminal

// «jh esperan»: lo que en un proyecto espera respuesta de quien lo mantiene (GET …/awaiting-reply).

import (
	"net/http"
	"net/url"
	"strconv"
	"time"
)

var ordenEsperan = orden{ruta: "esperan", args: "<org/proyecto>", opts: "[--dias N]", n: 1, valores: []string{"dias"}, hacer: (*peticion).esperan,
	ayuda: "Para quien mantiene: discusiones sin responder, preguntas sin respuesta aceptada, primeras contribuciones que nadie de la casa\ncontestó y sus colas (ofrecimientos, sugerencias a la wiki; a una persona, reportes, apelaciones y retenidos), desde hace más de N\ndías (7 sin --dias), lo que más lleva primero."}

var motivosDeEspera = map[string]string{"unanswered": "sin responder", "no_accepted_answer": "pregunta sin respuesta aceptada", "first_contribution": "primera contribución",
	"help_offer": "sin decidir", "wiki_suggestion": "sin decidir", "report": "sin resolver", "appeal": "sin resolver", "held": "sin aprobar"}

var clasesDeEspera = map[string]string{"discussion": "discusión", "issue": "issue", "proposal": "propuesta",
	"help_offer": "ofrecimiento de ayuda", "wiki_suggestion": "sugerencia a la wiki", "report": "reporte", "appeal": "apelación", "held": "texto retenido"}

func (p *peticion) esperan() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q := url.Values{}
	if v := p.valores["dias"]; v != "" {
		n, err := numero(v, "--dias")
		if err != nil {
			return err
		}
		q.Set("days", strconv.FormatUint(n, 10))
	}
	datos, err := p.api(http.MethodGet, base+"/awaiting-reply", q, nil)
	if err != nil {
		return err
	}
	return pintarRespuesta(p, datos, func(d struct {
		Days int  `json:"days"`
		More bool `json:"more"`
		Data []struct {
			Reason string    `json:"reason"`
			Kind   string    `json:"kind"`
			Number int       `json:"number"`
			Title  string    `json:"title"`
			Author string    `json:"author"`
			Since  time.Time `json:"since"`
			URL    string    `json:"url"`
		} `json:"data"`
	}) {
		if len(d.Data) == 0 {
			p.di("Nada espera respuesta desde hace más de %d días.", d.Days)
			return
		}
		for _, x := range d.Data {
			cosa := p.tr(clasesDeEspera[x.Kind])
			if x.Number > 0 {
				cosa += " " + strconv.Itoa(x.Number)
			}
			p.di("%s", partes(cosa, p.tr(motivosDeEspera[x.Reason]), "desde "+fecha(x.Since), linea(x.Title), arroba(x.Author), linea(x.URL)))
		}
		if d.More {
			p.di("Hay más: sube --dias para ver solo lo más antiguo.")
		}
	})
}
