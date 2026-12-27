package terminal

// El comentario fijado de una conversación.

import (
	"net/http"
	"strings"
)

func ordenesFijados() []orden {
	const donde = "<org/proyecto> <issue|propuesta|discusion> <número>"
	return []orden{
		{ruta: "fijado ver", args: donde, n: 3, hacer: (*peticion).fijadoVer,
			ayuda: "El comentario fijado arriba de la conversación."},
		{ruta: "fijado poner", args: donde + " <comentario>", n: 4, hacer: (*peticion).fijadoPoner,
			ayuda: "Fija un comentario por su id (pide project.land)."},
		{ruta: "fijado quitar", args: donde, n: 3, hacer: (*peticion).fijadoQuitar,
			ayuda: "Quita el comentario fijado."},
	}
}

func (p *peticion) rutaDeFijado() (string, error) {
	ruta, err := p.rutaDeResumen()
	if err != nil {
		return "", err
	}
	return strings.TrimSuffix(ruta, "/summary") + "/pin", nil
}

type fijadoJSON struct {
	Pin *struct {
		CommentID string `json:"comment_id"`
		Author    string `json:"author"`
		Body      string `json:"body"`
		PinnedBy  string `json:"pinned_by"`
	} `json:"pin"`
}

func (p *peticion) pintarFijado(d fijadoJSON) {
	if d.Pin == nil {
		p.di("No hay ningún comentario fijado.")
		return
	}
	p.di("%s", partes(linea(d.Pin.CommentID), linea(d.Pin.Author), p.tr("fijado por ")+linea(d.Pin.PinnedBy)))
	for _, l := range strings.Split(d.Pin.Body, "\n") {
		p.di("    %s", limpiar(l))
	}
}

func (p *peticion) fijadoVer() error {
	ruta, err := p.rutaDeFijado()
	if err != nil {
		return err
	}
	return leer(p, ruta, nil, p.pintarFijado)
}

func (p *peticion) fijadoPoner() error {
	ruta, err := p.rutaDeFijado()
	if err != nil {
		return err
	}
	id, err := p.idArg(3)
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPut, ruta, nil, map[string]any{"comment_id": id}, func(d fijadoJSON) {
		p.pintarFijado(d)
		p.paraDeshacer("fijado quitar", p.args[0], p.args[1], p.args[2])
	})
}

func (p *peticion) fijadoQuitar() error {
	ruta, err := p.rutaDeFijado()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodDelete, ruta, nil, nil, func(struct{}) { p.di("Fijado quitado.") })
}
