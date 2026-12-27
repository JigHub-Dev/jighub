package terminal

// «contribuir»: lo que un proyecto pide a quien va a proponer un cambio o abrir un issue. Se lee antes de tocar nada.

import (
	"fmt"
	"net/url"
	"time"

	"jighub/internal/authz"
	"jighub/internal/terminalid"
)

func ordenesContribuir() []orden {
	return []orden{
		{ruta: "contribuir", args: "<org/proyecto>", n: 1, hacer: (*peticion).contribuir,
			ayuda: "Antes de proponer: la guía del proyecto, su política de agentes, el código de conducta, cómo avisar de un fallo de seguridad,\nlas plantillas de propuesta y de discusión y quién puede proponer."},
		{ruta: "proyecto salud", args: "<org/proyecto>", opts: "[--plantilla CLAVE] [--licencia ID]", n: 1, valores: []string{"plantilla", "licencia"}, hacer: (*peticion).proyectoSalud,
			ayuda: "Qué tiene y qué le falta a un proyecto para quien llega (descripción, Léame, licencia, guía, conducta, política de seguridad…) y en\nqué ruta añadirlo. Con --plantilla guia (o readme, conducta, seguridad…), solo el texto de partida de ese archivo. Con --licencia mit (o\napache-2.0, bsd-3-clause, isc), solo el texto de esa licencia, si al proyecto le falta."},
	}
}

// saludArreglo es la orden que pone cada estándar que no es un archivo: lo que va después de «jh».
var saludArreglo = map[string]string{
	"descripcion": `proyecto editar %s --descripcion "qué es, en una frase"`,
	"temas":       "proyecto presentacion %s --temas tema1,tema2",
	"discusiones": "proyecto editar %s --discusiones si",
}

func (p *peticion) proyectoSalud() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q := url.Values{}
	clave := p.valores["plantilla"]
	if licencia := p.valores["licencia"]; licencia != "" {
		if clave != "" && clave != "licencia" {
			return uso("--licencia da el texto de la licencia: quita --plantilla.")
		}
		clave = "licencia"
		q.Set("license", licencia)
	} else if clave == "licencia" {
		return uso("Di cuál con --licencia: mit, apache-2.0, bsd-3-clause o isc.")
	}
	return leer(p, base+"/community-health", q, func(h struct {
		Standards []struct {
			Key      string `json:"key"`
			Template string `json:"template"`
			Label    string `json:"label"`
			Done     bool   `json:"done"`
			Detail   string `json:"detail"`
			AddAt    string `json:"add_at"`
			Setting  bool   `json:"setting"`
		} `json:"standards"`
		Pending bool `json:"pending"`
		Met     *int `json:"met"`
		Total   *int `json:"total"`
	}) {
		if clave != "" {
			for _, x := range h.Standards {
				if x.Key == clave && x.Template != "" {
					p.di("%s", limpiar(x.Template))
					return
				}
			}
			p.di("No hay texto de partida para «%s»: o ya está o no es un archivo con plantilla.", linea(clave))
			return
		}
		if h.Met != nil && h.Total != nil {
			p.di("%s cumple %d de %d.", linea(p.args[0]), *h.Met, *h.Total)
		}
		if h.Pending {
			p.di("El tronco todavía se está leyendo: algo que sale como que falta puede estar.")
		}
		archivos := false
		for _, x := range h.Standards {
			switch {
			case x.Done && x.Detail != "":
				p.di("tiene  %s: %s", linea(x.Label), linea(x.Detail))
			case x.Done:
				p.di("tiene  %s", linea(x.Label))
			case x.AddAt != "":
				archivos = true
				hint := ""
				if x.Template != "" {
					hint = p.tr(" (texto de partida: --plantilla ") + linea(x.Key) + ")"
				} else if x.Key == "licencia" {
					hint = p.tr(" (su texto: --licencia mit, apache-2.0, bsd-3-clause o isc)")
				}
				p.di("FALTA  %s: se añade en %s%s", linea(x.Label), linea(x.AddAt), hint)
			case x.Setting && saludArreglo[x.Key] != "":
				p.di("FALTA  %s: %s %s", linea(x.Label), terminalid.Nombre, fmt.Sprintf(p.tr(saludArreglo[x.Key]), linea(p.args[0])))
			case x.Setting:
				p.di("FALTA  %s: se cambia en los ajustes del proyecto", linea(x.Label))
			default:
				p.di("FALTA  %s", linea(x.Label))
			}
		}
		if archivos {
			yo, proyecto := terminalid.Nombre, linea(p.args[0])
			p.di("Un archivo se añade con: %s escribir %s --base @N --motivo T --poner RUTA (la RUTA de arriba; el @N de la punta lo dice «%s tronco %s»).", yo, proyecto, yo, proyecto)
		}
	})
}

// comoProponer dice las órdenes para quien no entra directo en el proyecto.
func (p *peticion) comoProponer(proyecto string) {
	yo := terminalid.Nombre
	p.di("No entras cambios directos: tu cambio va como propuesta. Dos formas:")
	p.di("  Pocos archivos: %s archivo cambiar %s <ruta> --buscar T --por T, o %s escribir %s (quedan como propuesta).", yo, proyecto, yo, proyecto)
	p.di("  Un trabajo más largo: %s proyecto derivar %s <organización>/<nombre>, cambia esa copia con jig y después %s proponer --derivado <organización>/<nombre>.", yo, proyecto, yo)
	p.di("  Derivar pide una organización donde puedas crear proyectos (vale tu espacio) y marcar «Crear proyectos nuevos vacíos» al aprobar «jh entrar» (lo hace el botón «Para proponer desde un derivado»). Sin ella: %s propuesta abrir %s --titulo T --base @N --parche ARCHIVO.", yo, proyecto)
}

// contribArchivos son los nombres de los archivos que contesta la API, en palabras.
var contribArchivos = map[string]string{"guia": "Guía para contribuir", "agentes": "Política de agentes", "conducta": "Código de conducta", "seguridad": "Seguridad", "soporte": "Soporte"}

// contribQuien dice en palabras quién puede proponer (community.ProposalsWho).
var contribQuien = map[string]string{"cerrado": "solo miembros", "humanos": "personas", "agentes-con-responsable": "personas y agentes con quien responda por ellos", "abierto": "cualquier cuenta, también agentes sin responsable"}

func (p *peticion) contribuir() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return leer(p, base+"/contributing", url.Values{}, func(c struct {
		ProposalsWho          string `json:"proposals_who"`
		RequiresAcceptedIssue bool   `json:"requires_accepted_issue"`
		Files                 []struct {
			Key  string `json:"key"`
			Path string `json:"path"`
			From string `json:"from"`
			Text string `json:"text"`
		} `json:"files"`
		Templates []struct {
			Template string `json:"template"`
			Name     string `json:"name"`
			About    string `json:"about"`
			From     string `json:"from"`
		} `json:"templates"`
		DiscussionTemplates []struct {
			Category string `json:"category"`
			From     string `json:"from"`
		} `json:"discussion_templates"`
		FirstTime bool   `json:"first_time"`
		Route     string `json:"route"`
		Welcome   *struct {
			Path string `json:"path"`
			From string `json:"from"`
			Text string `json:"text"`
		} `json:"welcome"`
		Participation struct {
			Limits []struct {
				Scope string    `json:"scope"`
				Kind  string    `json:"kind"`
				Until time.Time `json:"until"`
			} `json:"limits"`
			OpenCaps    *topesVistos `json:"open_caps"`
			OrgOpenCaps *topesVistos `json:"org_open_caps"`
			You         *struct {
				Comment    bool         `json:"comment"`
				Propose    bool         `json:"propose"`
				Discussion bool         `json:"discussion"`
				Why        []string     `json:"why"`
				Open       *topesVistos `json:"open"`
				OrgOpen    *topesVistos `json:"org_open"`
			} `json:"you"`
		} `json:"participation"`
	}) {
		who := p.tr(contribQuien[c.ProposalsWho])
		if who == "" {
			who = linea(c.ProposalsWho)
		}
		p.di("%s: pueden proponer %s.", linea(p.args[0]), who)
		if c.RequiresAcceptedIssue {
			p.di("Una propuesta necesita un issue aceptado.")
		}
		if c.Route == "propose" {
			if p.soloRecibe(base) {
				p.di("Solo recibe. %s", authz.ReceiveOnlyProposalPhrase)
			} else {
				p.comoProponer(linea(p.args[0]))
			}
		}
		if c.FirstTime {
			p.di("Es tu primera contribución a este proyecto.")
		}
		if w := c.Welcome; w != nil {
			from := linea(w.Path)
			if w.From != "" {
				from += p.tr(", heredado de ") + linea(w.From)
			}
			p.di("\nSaludo del proyecto a quien llega (%s):", from)
			p.di("%s", bloque(w.Text))
		}
		for _, l := range c.Participation.Limits {
			donde := "del proyecto"
			if l.Scope == "org" {
				donde = p.tr("de la organización")
			}
			p.di("Límite de interacción %s (%s) hasta %s.", donde, linea(l.Kind), l.Until.UTC().Format("2006-01-02 15:04 UTC"))
		}
		if m := c.Participation.OpenCaps; m != nil {
			p.pintarTopes(*m)
			if y := c.Participation.You; y != nil && y.Open != nil {
				p.di("Tú y tus agentes tienen abiertos: %d issues, %d propuestas y %d discusiones.", y.Open.Issues, y.Open.Proposals, y.Open.Discussions)
			}
		}
		if m := c.Participation.OrgOpenCaps; m != nil {
			p.di("Además, la organización pone topes entre todos sus proyectos:")
			p.pintarTopes(*m)
			if y := c.Participation.You; y != nil && y.OrgOpen != nil {
				p.di("En toda la organización tienen abiertos: %d issues, %d propuestas y %d discusiones.", y.OrgOpen.Issues, y.OrgOpen.Proposals, y.OrgOpen.Discussions)
			}
		}
		if y := c.Participation.You; y != nil && len(y.Why) > 0 {
			si := map[bool]string{true: "sí", false: "no"}
			p.di("Ahora puedes: comentar %s, proponer %s, abrir discusiones %s.", si[y.Comment], si[y.Propose], si[y.Discussion])
			for _, w := range y.Why {
				p.di("%s", linea(w))
			}
		}
		if len(c.Files) == 0 {
			p.di("No tiene guía ni política de agentes.")
		}
		for _, f := range c.Files {
			name := p.tr(contribArchivos[f.Key])
			if name == "" {
				name = linea(f.Key)
			}
			from := linea(f.Path)
			if f.From != "" {
				from += p.tr(", heredado de ") + linea(f.From)
			}
			p.di("\n%s (%s):", name, from)
			p.di("%s", bloque(f.Text))
		}
		for _, t := range c.Templates {
			heredada := ""
			if t.From != "" {
				heredada = p.tr(" (heredada de ") + linea(t.From) + ")"
			}
			p.di("Plantilla de propuesta --plantilla %s: %s. %s%s", linea(t.Template), linea(t.Name), linea(t.About), heredada)
			p.di("  Su texto, para rellenarlo: %s propuesta plantilla %s --plantilla %s", terminalid.Nombre, linea(p.args[0]), linea(t.Template))
		}
		for _, t := range c.DiscussionTemplates {
			heredada := ""
			if t.From != "" {
				heredada = " (de " + linea(t.From) + ")"
			}
			p.di("Plantilla de discusión de «%s»%s: %s discusion plantilla %s %s", linea(t.Category), heredada, terminalid.Nombre, linea(p.args[0]), linea(t.Category))
		}
	})
}
