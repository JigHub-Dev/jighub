package terminal

// El pulso de un proyecto: quién contribuye y el resumen de un periodo.

import (
	"io"
	"net/http"
	"net/url"
	"strings"
)

func ordenesPulso() []orden {
	return []orden{
		{ruta: "proyecto contribuyentes", args: "<org/proyecto>", opts: "[--dias N]", n: 1, valores: []string{"dias"}, hacer: (*peticion).proyectoContribuyentes,
			ayuda: "Quién contribuye: personas y agentes, con quién responde por cada agente, por orden alfabético (no se cuenta cuánto hizo\nnadie). Sin --dias, los últimos 90; con --dias 0, desde siempre."},
		{ruta: "proyecto resumen", args: "<org/proyecto>", opts: "[--dias N] [--desde AAAA-MM-DD] [--hasta AAAA-MM-DD] [--csv]", n: 1, valores: []string{"dias", "desde", "hasta"}, marcas: []string{"csv"}, hacer: (*peticion).proyectoResumen,
			ayuda: "Qué pasó en un periodo: qué entró y quedó en verde, issues y discusiones abiertas y cerradas, versiones y quién ayuda por\nprimera vez, y cuánto tardó la respuesta a la comunidad.\nSin opciones, los últimos 7 días. Con --csv saca las cifras de respuesta."},
		{ruta: "organizacion resumen", args: "<organización>", opts: "[--dias N] [--desde AAAA-MM-DD] [--hasta AAAA-MM-DD] [--csv]", n: 1, valores: []string{"dias", "desde", "hasta"}, marcas: []string{"csv"}, hacer: (*peticion).organizacionResumen,
			ayuda: "Qué se movió en un periodo entre los proyectos de la organización que puedes ver: totales, por proyecto y versiones.\nSin opciones, los últimos 7 días. Con --csv saca las cifras de respuesta."},
		{ruta: "organizacion esperan", args: "<organización>", opts: "[--dias N]", n: 1, valores: []string{"dias"}, hacer: (*peticion).organizacionEsperan,
			ayuda: "Para quien mantiene: lo que espera respuesta en los proyectos de la organización que mantienes, junto, lo que más lleva\nprimero (desde hace más de 7 días, o de --dias)."},
		{ruta: "organizacion comunidad", args: "<organización>", n: 1, hacer: (*peticion).organizacionComunidad,
			ayuda: "Qué les falta en comunidad a los proyectos de la organización que mantienes, y qué se arregla una vez en «perfil»."},
		{ruta: "proyecto mantienen", args: "<org/proyecto>", n: 1, hacer: (*peticion).proyectoMantienen,
			ayuda: "A quién preguntar: las reglas de CODEOWNERS con sus responsables y, si eres del proyecto, sus mantenedores.\nPara un solo archivo, «jh quien-revisa»."},
		{ruta: "proyecto responsables", args: "<org/proyecto>", opts: "[--buscar T] " + optPagina, n: 1, valores: append([]string{"buscar"}, paginadas...), hacer: (*peticion).proyectoResponsables,
			ayuda: "A quién puedes asignar un issue o una propuesta: miembros, externos con acceso o que escribieron, y sus agentes. --buscar deja los\nque empiezan así. Pide project.land."},
	}
}

type contribuyenteJSON struct {
	Handle            string   `json:"handle"`
	Responsible       string   `json:"responsible"`
	ResponsibleKind   string   `json:"responsible_kind"`
	ResponsibleHidden bool     `json:"responsible_hidden"`
	Does              []string `json:"does"`
	Recognized        []string `json:"recognized"`
	New               bool     `json:"new"`
}

// diasOpcion pasa --dias a la consulta tal como llega; el servidor decide qué admite.
func (p *peticion) diasOpcion(q url.Values) error {
	v, ok := p.valores["dias"]
	if !ok {
		return nil
	}
	if v != "0" {
		if _, err := numero(v, "--dias"); err != nil {
			return err
		}
	}
	q.Set("days", v)
	return nil
}

func contribuyente(c contribuyenteJSON, agente bool) string {
	quien := linea(c.Handle)
	if agente {
		switch {
		case c.ResponsibleHidden && c.ResponsibleKind == "org":
			quien += " (de una organización privada)"
		case c.ResponsibleHidden:
			quien += " (de una persona que no publica su perfil)"
		case c.Responsible != "":
			quien += " (de " + linea(c.Responsible) + ")"
		}
	}
	nuevo := ""
	if c.New {
		nuevo = "primera vez"
	}
	anotado := ""
	if len(c.Recognized) > 0 {
		anotado = "reconocido a mano: " + linea(strings.Join(c.Recognized, ", "))
	}
	return partes(quien, linea(strings.Join(c.Does, ", ")), anotado, nuevo)
}

func (p *peticion) proyectoContribuyentes() error {
	ruta, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q := url.Values{}
	if err := p.diasOpcion(q); err != nil {
		return err
	}
	return leer(p, ruta+"/contributors", q, func(x struct {
		People    []contribuyenteJSON `json:"people"`
		Agents    []contribuyenteJSON `json:"agents"`
		Unnamed   int                 `json:"unnamed"`
		Unlinked  bool                `json:"unlinked_changes"`
		Truncated bool                `json:"truncated"`
	}) {
		if len(x.People) > 0 {
			p.di("Personas:")
			for _, c := range x.People {
				p.di("  %s", contribuyente(c, false))
			}
		}
		if len(x.Agents) > 0 {
			p.di("Agentes:")
			for _, c := range x.Agents {
				p.di("  %s", contribuyente(c, true))
			}
		}
		if len(x.People) == 0 && len(x.Agents) == 0 && x.Unnamed == 0 {
			p.di("Nadie en ese periodo.")
		}
		if x.Unnamed > 0 {
			p.di("Cuentas que no publican su perfil: %d.", x.Unnamed)
		}
		if x.Unlinked {
			p.di("Hay cambios sin cuenta vinculada: quien los hizo no sale.")
		}
		if x.Truncated {
			p.di("Hay más cuentas de las que se enseñan.")
		}
	})
}

type listaPeriodoJSON struct {
	Total int `json:"total"`
	Items []struct {
		Number int    `json:"number"`
		Title  string `json:"title"`
		Reason string `json:"reason"`
	} `json:"items"`
}

func (p *peticion) listaPeriodo(titulo string, l *listaPeriodoJSON) {
	if l == nil || l.Total == 0 {
		return
	}
	p.di("%s: %d", titulo, l.Total)
	for _, it := range l.Items {
		p.di("  #%d %s", it.Number, partes(linea(it.Title), linea(it.Reason)))
	}
}

func (p *peticion) proyectoResumen() error {
	ruta, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q := url.Values{}
	if err := p.diasOpcion(q); err != nil {
		return err
	}
	for opcion, campo := range map[string]string{"desde": "since", "hasta": "until"} {
		if v := p.valores[opcion]; v != "" {
			q.Set(campo, v)
		}
	}
	if p.marcas["csv"] {
		return p.respuestaCSV(ruta+"/pulse", q)
	}
	return leer(p, ruta+"/pulse", q, func(x struct {
		Responses saludRespuestaJSON `json:"response_health"`
		Landed    int                `json:"landed"`
		Verified  int                `json:"verified"`
		Pending   int                `json:"pending"`
		Reverted  int                `json:"reverted"`
		Changes   []struct {
			Tx     uint64 `json:"tx"`
			Motive string `json:"motive"`
		} `json:"verified_changes"`
		IssuesOpened      *listaPeriodoJSON `json:"issues_opened"`
		IssuesClosed      *listaPeriodoJSON `json:"issues_closed"`
		DiscussionsOpened *listaPeriodoJSON `json:"discussions_opened"`
		DiscussionsClosed *listaPeriodoJSON `json:"discussions_closed"`
		Releases          []struct {
			Tag   string `json:"tag"`
			Tx    uint64 `json:"tx"`
			Trunk string `json:"trunk"`
		} `json:"releases"`
		Newcomers []contribuyenteJSON `json:"newcomers"`
	}) {
		p.di("Entraron %d cambios: %d en verde, %d sin probar y %d revertidos.", x.Landed, x.Verified, x.Pending, x.Reverted)
		p.saludRespuesta(x.Responses)
		for _, c := range x.Changes {
			p.di("  @%s %s", n10(c.Tx), p.motivoCorto(c.Motive))
		}
		if len(x.Releases) > 0 {
			p.di("Versiones publicadas:")
			for _, v := range x.Releases {
				p.di("  %s (%s)", linea(v.Tag), version{Tx: v.Tx, Trunk: v.Trunk}.en())
			}
		}
		p.listaPeriodo("Issues abiertos", x.IssuesOpened)
		p.listaPeriodo("Issues cerrados", x.IssuesClosed)
		p.listaPeriodo("Discusiones abiertas", x.DiscussionsOpened)
		p.listaPeriodo("Discusiones cerradas", x.DiscussionsClosed)
		if len(x.Newcomers) > 0 {
			p.di("Ayudan por primera vez:")
			for _, c := range x.Newcomers {
				p.di("  %s", contribuyente(c, c.ResponsibleKind != ""))
			}
		}
	})
}

// respuestaCSV saca las cifras de respuesta de un resumen tal como las da el servidor.
func (p *peticion) respuestaCSV(ruta string, q url.Values) error {
	q.Set("format", "csv")
	datos, err := p.api(http.MethodGet, ruta, q, nil)
	if err != nil {
		return err
	}
	_, err = io.WriteString(p.out, limpiar(string(datos)))
	return err
}

func (p *peticion) proyectoMantienen() error {
	ruta, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return leer(p, ruta+"/maintainers", nil, func(x struct {
		Unread    string `json:"unread_reason"`
		Truncated bool   `json:"truncated"`
		Areas     []struct {
			Pattern string `json:"pattern"`
			Owners  []struct {
				User string `json:"user"`
			} `json:"owners"`
		} `json:"areas"`
		Maintainers []struct {
			Handle string `json:"handle"`
		} `json:"maintainers"`
	}) {
		switch {
		case x.Unread != "":
			p.di("CODEOWNERS no se leyó entero: %s", linea(x.Unread))
		case len(x.Areas) == 0:
			p.di("El proyecto no reparte sus partes en CODEOWNERS.")
		}
		for _, a := range x.Areas {
			who := ""
			for _, o := range a.Owners {
				who += " @" + linea(o.User)
			}
			if who == "" {
				who = p.tr(" sin responsable")
			}
			p.di("%s:%s", linea(a.Pattern), who)
		}
		if x.Truncated {
			p.di("Hay más reglas en CODEOWNERS.")
		}
		if len(x.Maintainers) > 0 {
			who := ""
			for _, m := range x.Maintainers {
				who += " @" + linea(m.Handle)
			}
			p.di("Mantienen el proyecto:%s", who)
		}
	})
}

func (p *peticion) proyectoResponsables() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	if v := p.valores["buscar"]; v != "" {
		q.Set("q", v)
	}
	type posible struct {
		Handle string `json:"handle"`
		Name   string `json:"display_name"`
		Kind   string `json:"kind"`
		Status *struct {
			Message      string `json:"message"`
			Availability string `json:"availability"`
			ExpiresAt    string `json:"expires_at"`
		} `json:"status"`
	}
	return lista(p, base+"/assignees", q, "Nadie cumple eso.", func(x posible) {
		tipo := "persona"
		if x.Kind == "agent" {
			tipo = "agente"
		}
		estado := ""
		if st := x.Status; st != nil {
			estado = strings.TrimSpace(st.Availability + " " + st.Message)
			if st.ExpiresAt != "" {
				estado += " (vence " + st.ExpiresAt + ")"
			}
		}
		p.di("%s", partes(arroba(x.Handle), tipo, linea(x.Name), linea(estado)))
	})
}
