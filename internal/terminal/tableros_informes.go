package terminal

// ---- informes de estado de un tablero ----

import (
	"net/http"
	"strings"
)

// estadosDeInforme es como se escriben en la terminal; también vale el nombre de la API.
var estadosDeInforme = map[string]string{
	"en-plazo": "on_track", "en-riesgo": "at_risk", "atrasado": "off_track", "terminado": "complete", "parado": "inactive",
}

func ordenesInformesDeTablero() []orden {
	const t = "<organización> <número>"
	return []orden{
		{ruta: "tablero informes", args: t, opts: "[--cursor C]", n: 2, valores: []string{"cursor"}, hacer: (*peticion).tableroInformes, ayuda: "Los informes de estado de un tablero, el más nuevo primero."},
		{ruta: "tablero informe publicar", args: t, opts: "--estado en-plazo|en-riesgo|atrasado|terminado|parado [" + optTexto + "] [--inicio AAAA-MM-DD] [--fin AAAA-MM-DD]", n: 2,
			valores: append([]string{"estado", "inicio", "fin"}, conTexto...), hacer: (*peticion).tableroInformePublicar, ayuda: "Publica cómo va un tablero. No se edita: se publica otro. --estado dice aquí la marcha del trabajo, no la columna de un\nissue (esa es «issue clasificar --estado»)."},
		{ruta: "tablero informe borrar", args: t + " <id>", n: 3, hacer: (*peticion).tableroInformeBorrar, ayuda: "Borra un informe. Lo hace una persona: con un agente responde que no."},
	}
}

type informeDeTablero struct {
	ID        string  `json:"id"`
	URL       string  `json:"url"` // solo al publicarlo
	Status    string  `json:"status"`
	Body      string  `json:"body"`
	StartsOn  *string `json:"starts_on"`
	TargetOn  *string `json:"target_on"`
	Author    string  `json:"author"`
	CreatedAt string  `json:"created_at"`
}

func nombreDeEstado(api string) string {
	for nombre, v := range estadosDeInforme {
		if v == api {
			return nombre
		}
	}
	return api
}

func (p *peticion) tableroInformes() error {
	ruta, err := p.tableroRuta("status-updates")
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	return leer(p, ruta, q, func(d struct {
		Data      []informeDeTablero `json:"data"`
		Truncated bool               `json:"truncated"`
		Next      string             `json:"next_cursor"`
	}) {
		switch {
		case len(d.Data) > 0:
		case p.valores["cursor"] != "":
			p.di("No hay informes anteriores.")
		default:
			p.di("Todavía no hay informes.")
		}
		for _, u := range d.Data {
			fechas := ""
			if u.StartsOn != nil {
				fechas += "desde " + linea(*u.StartsOn)
			}
			if u.TargetOn != nil {
				fechas = strings.TrimSpace(fechas + " para " + linea(*u.TargetOn))
			}
			p.di("%s", partes(linea(nombreDeEstado(u.Status)), linea(u.Author), linea(u.CreatedAt), fechas, "id "+linea(u.ID)))
			for _, l := range strings.Split(u.Body, "\n") {
				if strings.TrimSpace(l) != "" {
					p.di("    %s", linea(l))
				}
			}
		}
		switch {
		case d.Next != "":
			p.di("Hay más: --cursor %s", linea(d.Next))
		case d.Truncated:
			p.di("Hay más informes, anteriores: solo se pueden leer los %d más recientes.", len(d.Data))
		}
	})
}

func (p *peticion) tableroInformePublicar() error {
	ruta, err := p.tableroRuta("status-updates")
	if err != nil {
		return err
	}
	estado := p.valores["estado"]
	if v, ok := estadosDeInforme[estado]; ok {
		estado = v
	}
	if estado == "" {
		return uso("Di cómo va con --estado en-plazo, en-riesgo, atrasado, terminado o parado.")
	}
	cuerpo := map[string]any{"status": estado}
	_, directo := p.valores["texto"]
	_, deArchivo := p.valores["texto-de"]
	if directo || deArchivo {
		t, err := p.texto("texto", false)
		if err != nil {
			return err
		}
		cuerpo["body"] = t
	}
	if v, ok := p.valores["inicio"]; ok {
		cuerpo["starts_on"] = v
	}
	if v, ok := p.valores["fin"]; ok {
		cuerpo["target_on"] = v
	}
	return hecho(p, http.MethodPost, ruta, nil, cuerpo, func(u informeDeTablero) {
		p.di("Publicado: id %s.", linea(u.ID))
		if u.URL != "" {
			p.di("%s", linea(u.URL))
		}
	})
}

func (p *peticion) tableroInformeBorrar() error {
	ruta, err := p.tableroRuta("status-updates", p.args[2])
	if err != nil {
		return err
	}
	return p.hechoTablero(http.MethodDelete, ruta, nil)
}
