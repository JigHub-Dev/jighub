package terminal

// «jh esperar discusion»: quien preguntó aguarda con una sola orden a que la pregunta tenga respuesta aceptada o, en lo que
// no es una pregunta (o con --comentario), a que llegue un comentario nuevo.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"

	"jighub/internal/espera"
)

type discusionEsperada struct {
	Number     int          `json:"number"`
	Title      string       `json:"title"`
	State      string       `json:"state"`
	Answered   *bool        `json:"answered"` // solo en preguntas
	Answer     string       `json:"answer_comment_id"`
	Comments   int          `json:"comments"`
	URL        string       `json:"url"`
	Thread     []comentario `json:"thread"`
	NextCursor string       `json:"thread_next_cursor"`
}

func (p *peticion) esperarDiscusion() error {
	ruta, err := p.discusionRuta()
	if err != nil {
		return err
	}
	antes := -1
	return p.aguardar(func() (vistazo, error) {
		datos, err := p.api(http.MethodGet, ruta, url.Values{"limit": {"1"}}, nil)
		if err != nil {
			return vistazo{}, err
		}
		var x discusionEsperada
		if json.Unmarshal(datos, &x) != nil || x.Number == 0 {
			return vistazo{}, noSeEntiende()
		}
		if antes < 0 {
			antes = x.Comments
		}
		porComentario := p.marcas["comentario"] || x.Answered == nil
		v := vistazo{datos: datos, falta: p.tr("una respuesta aceptada"), pinta: func() {
			p.di("#%d %s", x.Number, linea(x.Title))
			p.di("%s", linea(x.URL))
			if x.Answer != "" {
				p.pintaRespuesta(ruta, x.Answer)
			}
		}}
		if porComentario {
			v.falta = p.tr("un comentario nuevo")
		}
		switch {
		case x.Answered != nil && *x.Answered:
			v.acabo, v.motivo = true, espera.MotivoRespondida
		case porComentario && x.Comments > antes:
			v.acabo, v.motivo = true, espera.MotivoNovedades
			v.pinta = func() {
				p.di("#%d %s", x.Number, linea(x.Title))
				p.di("Hay %d comentario(s) nuevo(s): «discusion ver» los enseña.", x.Comments-antes)
				p.di("%s", linea(x.URL))
			}
		case x.State == "cerrada":
			v.acabo, v.err, v.motivo = true, fallo(salidaRechazo, fmt.Sprintf("La discusión #%d se cerró sin %s.", x.Number, v.falta)), espera.MotivoCerrada
		}
		return v, nil
	})
}

// pintaRespuesta busca la respuesta aceptada en las páginas del hilo y la enseña; si no la alcanza, queda su id.
func (p *peticion) pintaRespuesta(ruta, id string) {
	q := url.Values{"limit": {"100"}}
	for range maxPaginasEspera {
		datos, err := p.api(http.MethodGet, ruta, q, nil)
		var x discusionEsperada
		if err != nil || json.Unmarshal(datos, &x) != nil {
			break
		}
		for _, c := range x.Thread {
			if c.ID == id {
				p.di("\nRespuesta aceptada:")
				p.comentario(c)
				return
			}
		}
		if x.NextCursor == "" {
			break
		}
		q.Set("cursor", x.NextCursor)
	}
	p.di("Respuesta aceptada: id %s", linea(id))
}
