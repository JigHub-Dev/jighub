package terminal

// La actividad de un proyecto (para un programa que sondea) y lo que se le añade a un cambio que ya entró: etiquetas y
// descripción.

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

func ordenesActividad() []orden {
	return []orden{
		{ruta: "actividad", args: "<org/proyecto>", opts: "[--desde-ahora] " + optPagina, n: 1, valores: paginadas, marcas: []string{"desde-ahora"}, hacer: (*peticion).actividad,
			ayuda: "Lo que pasa en un proyecto, del más viejo al más nuevo. Siempre da un --cursor para seguir desde ahí. Con --desde-ahora no trae\nnada: solo el cursor de este momento."},
		{ruta: "cambio etiquetas", args: "<org/proyecto> <@N>", opts: optLista, n: 2, valores: enLista, hacer: (*peticion).cambioEtiquetas,
			ayuda: "Pone y quita etiquetas de un cambio que ya entró, separadas por comas. Las demás se quedan."},
		{ruta: "cambio describir", args: "<org/proyecto> <@N>", opts: optTexto, n: 2, valores: conTexto, hacer: (*peticion).cambioDescribir,
			ayuda: "Escribe la descripción larga de un cambio; el motivo que puso su agente no se toca."},
	}
}

func (p *peticion) actividad() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	if p.marcas["desde-ahora"] {
		if q.Get("cursor") != "" {
			return uso("--desde-ahora y --cursor no van juntos.")
		}
		q.Set("start", "now")
	}
	return leer(p, base+"/events", q, func(pg pagina[struct {
		Type      string    `json:"type"`
		Actor     string    `json:"actor"`
		Title     string    `json:"title"`
		Body      string    `json:"body"`
		Tx        *uint64   `json:"tx"`
		CreatedAt time.Time `json:"created_at"`
	}]) {
		for _, e := range pg.Data {
			tx := ""
			if e.Tx != nil {
				tx = "@" + n10(*e.Tx)
			}
			p.di("%s", partes(fecha(e.CreatedAt), linea(e.Type), arroba(e.Actor), tx, linea(e.Title)))
			p.cuerpo(e.Body)
		}
		if len(pg.Data) == 0 {
			p.di("Nada nuevo.")
		}
		if pg.NextCursor != nil {
			p.di("Para seguir: --cursor %s", linea(*pg.NextCursor))
		}
	})
}

func (p *peticion) cambioEtiquetas() error {
	ruta, err := p.cambioRuta()
	if err != nil {
		return err
	}
	poner, quitar, err := p.ponerQuitar()
	if err != nil {
		return err
	}
	// La API las pone de una en una: si una falla, se dice cuál y cuántas quedaron hechas.
	hechas := 0
	for _, paso := range []struct {
		metodo  string
		nombres []string
	}{{http.MethodDelete, quitar}, {http.MethodPut, poner}} {
		for _, n := range paso.nombres {
			if _, err := p.api(paso.metodo, ruta+"/labels/"+url.PathEscape(n), nil, nil); err != nil {
				var f *falla
				if errors.As(err, &f) {
					f.msg += fmt.Sprintf("\nFalló con la etiqueta «%s»; antes de ella quedaron hechos %d cambios.", linea(n), hechas)
				}
				return err
			}
			hechas++
		}
	}
	return leer(p, ruta, nil, func(x struct {
		Tx     uint64 `json:"tx"`
		Labels []struct {
			Name string `json:"name"`
		} `json:"labels"`
	}) {
		var nombres []string
		for _, l := range x.Labels {
			nombres = append(nombres, l.Name)
		}
		p.di("@%s, etiquetas: %s", n10(x.Tx), enumera(nombres, ""))
	})
}

func (p *peticion) cambioDescribir() error {
	ruta, err := p.cambioRuta()
	if err != nil {
		return err
	}
	texto, err := p.texto("texto", true)
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPut, ruta+"/description", nil, map[string]string{"body": texto}, func(struct{}) { p.di("Descripción guardada.") })
}
