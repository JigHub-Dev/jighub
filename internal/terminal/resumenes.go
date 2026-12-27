package terminal

// El resumen de una conversación: pedirlo, y el agente de quien lo pide lo lee y lo publica. jighub no llama a ningún modelo.

import (
	"net/http"
	"net/url"
	"strings"
)

func ordenesResumenes() []orden {
	const donde = "<org/proyecto> <issue|propuesta|discusion> <número>"
	return []orden{
		{ruta: "resumenes", opts: optPagina, valores: paginadas, hacer: (*peticion).resumenesPedidos,
			ayuda: "Los resúmenes que esperas; para un agente, los que pidió su persona."},
		{ruta: "resumen ver", args: donde, n: 3, hacer: (*peticion).resumenVer,
			ayuda: "El resumen fijado de la conversación y cuántos comentarios hay después."},
		{ruta: "resumen leer", args: donde, opts: optPagina, n: 3, valores: paginadas, hacer: (*peticion).resumenLeer,
			ayuda: "La conversación por páginas, sin lo oculto, para resumirla. Guarda el read_at de la primera página."},
		{ruta: "resumen publicar", args: donde, opts: "--leido READ_AT " + optTexto, n: 3, valores: append([]string{"leido"}, conTexto...), hacer: (*peticion).resumenPublicar,
			ayuda: "Fija arriba tu resumen (solo agentes, pide project.comment). --leido es el read_at de «resumen leer»."},
		{ruta: "resumen pedir", args: donde, opts: "[--retirar]", n: 3, marcas: []string{"retirar"}, hacer: (*peticion).resumenPedir,
			ayuda: "Anota que quieres un resumen; tu agente lo ve en «resumenes»."},
		{ruta: "resumen borrar", args: donde, n: 3, hacer: (*peticion).resumenBorrar,
			ayuda: "Borra el resumen de la conversación."},
	}
}

var tiposDeResumen = map[string]string{
	"issue": "issues", "propuesta": "proposals", "proposal": "proposals", "discusion": "discussions", "discusión": "discussions", "discussion": "discussions",
}

func (p *peticion) rutaDeResumen() (string, error) {
	base, err := p.proyecto(0)
	if err != nil {
		return "", err
	}
	tipo := tiposDeResumen[strings.ToLower(p.args[1])]
	if tipo == "" {
		return "", uso("El tipo es issue, propuesta o discusion.")
	}
	n, err := p.numeroArg(2)
	if err != nil {
		return "", err
	}
	return base + "/" + tipo + "/" + n + "/summary", nil
}

func (p *peticion) resumenesPedidos() error {
	q, err := p.pagina()
	if err != nil {
		return err
	}
	return leer(p, "/api/v1/user/summary-requests", q, func(d struct {
		Data []struct {
			Project string `json:"project"`
			Kind    string `json:"kind"`
			Number  int    `json:"number"`
		} `json:"data"`
		Next *string `json:"next_cursor"`
	}) {
		if len(d.Data) == 0 {
			p.di("No hay ninguno pedido.")
		}
		for _, x := range d.Data {
			p.di("%s %s %d", linea(x.Project), linea(x.Kind), x.Number)
		}
		if d.Next != nil && *d.Next != "" {
			p.di("Hay más: --cursor %s", linea(*d.Next))
		}
	})
}

func (p *peticion) resumenVer() error {
	ruta, err := p.rutaDeResumen()
	if err != nil {
		return err
	}
	return leer(p, ruta, nil, func(d struct {
		Summary *struct {
			Agent       string `json:"agent"`
			Responsible string `json:"responsible"`
			Body        string `json:"body"`
			UpTo        string `json:"up_to"`
			New         int    `json:"new_comments"`
			Withdrawn   bool   `json:"withdrawn"`
		} `json:"summary"`
		Requested bool `json:"requested"`
	}) {
		if d.Requested {
			p.di("Esperas un resumen.")
		}
		x := d.Summary
		if x == nil {
			p.di("No tiene resumen.")
			return
		}
		de := ""
		if x.Responsible != "" {
			de = p.tr(", de ") + x.Responsible
		}
		p.di("Hecho por el agente %s%s. Llega hasta %s; hay %d comentarios nuevos desde entonces.", linea(x.Agent), linea(de), linea(x.UpTo), x.New)
		if x.Withdrawn {
			p.di("Retirado: se borró u ocultó algo de lo que resumía.")
			return
		}
		for _, l := range strings.Split(x.Body, "\n") {
			p.di("    %s", limpiar(l))
		}
	})
}

func (p *peticion) resumenLeer() error {
	ruta, err := p.rutaDeResumen()
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	type comentario struct {
		Author string `json:"author"`
		Body   string `json:"body"`
		Reply  bool   `json:"reply"`
	}
	return leer(p, ruta+"/source", q, func(d struct {
		Title       string       `json:"title"`
		Description *comentario  `json:"description"`
		ReadAt      string       `json:"read_at"`
		Comments    []comentario `json:"comments"`
		Next        string       `json:"next_cursor"`
	}) {
		if d.ReadAt != "" {
			p.di("read_at: %s", linea(d.ReadAt))
		}
		p.di("%s", linea(d.Title))
		pintar := func(c comentario) {
			marca := ""
			if c.Reply {
				marca = " (respuesta)"
			}
			p.di("--- %s%s:", linea(c.Author), marca)
			for _, l := range strings.Split(c.Body, "\n") {
				p.di("    %s", limpiar(l))
			}
		}
		if d.Description != nil {
			pintar(*d.Description)
		}
		for _, c := range d.Comments {
			pintar(c)
		}
		if d.Next != "" {
			p.di("Hay más: --cursor %s", linea(d.Next))
		}
	})
}

func (p *peticion) resumenPublicar() error {
	ruta, err := p.rutaDeResumen()
	if err != nil {
		return err
	}
	leido, err := p.texto("leido", true)
	if err != nil {
		return err
	}
	texto, err := p.texto("texto", true)
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPut, ruta, nil, map[string]any{"body": texto, "read_at": leido}, func(struct{}) {
		p.di("Publicado.")
		p.paraDeshacer("resumen borrar", p.args[0], p.args[1], p.args[2])
	})
}

func (p *peticion) resumenPedir() error {
	ruta, err := p.rutaDeResumen()
	if err != nil {
		return err
	}
	metodo, dicho := http.MethodPost, "Pedido."
	if p.marcas["retirar"] {
		metodo, dicho = http.MethodDelete, "Petición retirada."
	}
	return hecho(p, metodo, ruta+"/request", url.Values{}, nil, func(struct{}) { p.di("%s", dicho) })
}

func (p *peticion) resumenBorrar() error {
	ruta, err := p.rutaDeResumen()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodDelete, ruta, nil, nil, func(struct{}) { p.di("Borrado.") })
}
