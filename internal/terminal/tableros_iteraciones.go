package terminal

import (
	"net/http"
	"strings"
)

func (p *peticion) tableroIteracionPasar() error {
	ruta, err := p.tableroRuta("fields", p.args[2], "iterations", p.args[3], "rollover")
	if err != nil {
		return err
	}
	in := map[string]any{"to": strings.TrimSpace(p.valores["a"])}
	return hecho(p, http.MethodPost, ruta, nil, in, func(r struct {
		Moved int `json:"moved"`
		To    struct {
			Title string `json:"title"`
		} `json:"to"`
	}) {
		p.di("Pasados %d a «%s».", r.Moved, linea(r.To.Title))
	})
}
