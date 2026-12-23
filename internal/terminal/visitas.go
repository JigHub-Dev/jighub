package terminal

// Lo nuevo de una conversación desde la última visita.

import (
	"net/http"
	"strings"
)

func ordenesVisitas() []orden {
	const donde = "<org/proyecto> <issue|propuesta|discusion> <número>"
	return []orden{
		{ruta: "novedades lista", args: "<org/proyecto>", n: 1, hacer: (*peticion).novedadesLista,
			ayuda: "Las conversaciones que visitaste y tienen comentarios nuevos."},
		{ruta: "novedades ver", args: donde, n: 3, hacer: (*peticion).novedadesVer,
			ayuda: "Los comentarios de otros desde tu última visita. No mueve la marca."},
		{ruta: "novedades vistas", args: donde, n: 3, hacer: (*peticion).novedadesVistas,
			ayuda: "Da por visto todo lo que hay en la conversación."},
		{ruta: "discusion leidas", args: "<org/proyecto>", n: 1, hacer: (*peticion).discusionesLeidas,
			ayuda: "Marca como leídas todas las discusiones del proyecto: dejan de contar comentarios nuevos."},
	}
}

func (p *peticion) discusionesLeidas() error {
	ruta, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPost, ruta+"/discussions/visit-all", nil, nil, func(struct{}) { p.di("Apuntado.") })
}

func (p *peticion) rutaDeVisita() (string, error) {
	ruta, err := p.rutaDeResumen()
	if err != nil {
		return "", err
	}
	return strings.TrimSuffix(ruta, "/summary") + "/visit", nil
}

func (p *peticion) novedadesVer() error {
	ruta, err := p.rutaDeVisita()
	if err != nil {
		return err
	}
	return leer(p, ruta, nil, func(d struct {
		LastSeenAt string `json:"last_seen_at"`
		New        int    `json:"new_comments"`
		Comments   []struct {
			Author string `json:"author"`
			Body   string `json:"body"`
		} `json:"comments"`
	}) {
		if d.LastSeenAt == "" {
			p.di("No la habías visitado: márcala con «novedades vistas» cuando la leas.")
			return
		}
		p.di("Comentarios nuevos desde %s: %d.", linea(d.LastSeenAt), d.New)
		for _, c := range d.Comments {
			p.di("--- %s:", linea(c.Author))
			for _, l := range strings.Split(c.Body, "\n") {
				p.di("    %s", limpiar(l))
			}
		}
	})
}

func (p *peticion) novedadesVistas() error {
	ruta, err := p.rutaDeVisita()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPost, ruta, nil, nil, func(struct{}) { p.di("Apuntado.") })
}

func (p *peticion) novedadesLista() error {
	ruta, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return leer(p, ruta+"/unseen", nil, func(d struct {
		Conversations []struct {
			Kind   string `json:"kind"`
			Number int    `json:"number"`
			New    int    `json:"new_comments"`
		} `json:"conversations"`
		Truncated bool `json:"truncated"`
	}) {
		if len(d.Conversations) == 0 {
			p.di("Nada nuevo en lo que has visitado.")
			return
		}
		for _, c := range d.Conversations {
			p.di("%s #%d: %d sin ver", linea(c.Kind), c.Number, c.New)
		}
		if d.Truncated {
			p.di("Hay más: salen %d (el tope). Las siguientes salen según abras estas.", len(d.Conversations))
		}
	})
}
