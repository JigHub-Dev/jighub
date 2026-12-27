package terminal

// Plantillas de issue desde la terminal: «issue plantillas» dice qué pide cada una (GET …/issue-templates) y «issue abrir»
// manda las respuestas de un formulario con --campo y --campo-de, que la API valida como el formulario de la web.

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"jighub/internal/terminalid"
)

type campoDePlantilla struct {
	ID              string   `json:"id"`
	Type            string   `json:"type"`
	Label           string   `json:"label"`
	Description     string   `json:"description"`
	Required        bool     `json:"required"`
	Options         []string `json:"options"`
	Multiple        bool     `json:"multiple"`
	RequiredOptions []string `json:"required_options"`
	Value           string   `json:"value"`
	Placeholder     string   `json:"placeholder"`
}

type plantillaDeIssue struct {
	ID           string             `json:"template"`
	Name         string             `json:"name"`
	About        string             `json:"about"`
	TitlePrefix  string             `json:"title_prefix"`
	Labels       []string           `json:"labels"`
	Body         string             `json:"body"`
	Instructions string             `json:"instructions"`
	Fields       []campoDePlantilla `json:"fields"`
}

type catalogoDePlantillas struct {
	BlankEnabled *bool              `json:"blank_enabled"`
	Templates    []plantillaDeIssue `json:"templates"`
	ContactLinks []struct {
		Name  string `json:"name"`
		URL   string `json:"url"`
		About string `json:"about"`
	} `json:"contact_links"`
	InheritedFrom string `json:"inherited_from"`
}

func (p *peticion) issuePlantillas() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	datos, err := p.api(http.MethodGet, base+"/issue-templates", nil, nil)
	if err != nil {
		return err
	}
	pedida := strings.TrimSpace(p.valores["plantilla"])
	if pedida != "" {
		var c catalogoDePlantillas
		if json.Unmarshal(datos, &c) != nil {
			return fallo(salidaServidor, "El servidor contestó algo que no se entiende.")
		}
		if !slices.ContainsFunc(c.Templates, func(t plantillaDeIssue) bool { return t.ID == pedida }) {
			var hay []string
			for _, t := range c.Templates {
				hay = append(hay, linea(t.ID))
			}
			return fallo(salidaNoExiste, "El proyecto no tiene esa plantilla. Tiene: "+strings.Join(hay, ", ")+".")
		}
	}
	return pintarRespuesta(p, datos, func(c catalogoDePlantillas) {
		if c.InheritedFrom != "" {
			p.di("El proyecto no trae plantillas propias: son las de %s.", linea(c.InheritedFrom))
		}
		if c.BlankEnabled != nil && !*c.BlankEnabled {
			p.di("Este proyecto solo admite issues con plantilla.")
		}
		for _, l := range c.ContactLinks {
			p.di("En lugar de un issue, el proyecto remite a %s", partes(linea(l.Name)+":", linea(l.URL), linea(l.About)))
		}
		if len(c.Templates) == 0 {
			p.di("Este proyecto no tiene plantillas de issue.")
			return
		}
		for _, t := range c.Templates {
			if pedida != "" && t.ID != pedida {
				continue
			}
			p.di("%s", partes(linea(t.ID), linea(t.Name), linea(t.About), linea(strings.Join(t.Labels, ", "))))
			if pedida != "" {
				p.plantillaEntera(t)
			} else if len(t.Fields) > 0 {
				var campos []string
				for _, f := range t.Fields {
					marca := ""
					if f.Required || len(f.RequiredOptions) > 0 {
						marca = "*"
					}
					campos = append(campos, linea(f.ID)+marca)
				}
				p.di("  Campos (* obligatorio): %s", strings.Join(campos, ", "))
			}
		}
		if pedida == "" {
			p.di("Qué pide una y cómo abrir con ella: %s issue plantillas %s --plantilla ID", terminalid.Nombre, linea(p.args[0]))
		}
	})
}

// plantillaEntera dice qué hay que escribir para abrir con t, y la orden.
func (p *peticion) plantillaEntera(t plantillaDeIssue) {
	if t.TitlePrefix != "" {
		// linea quita el espacio final, que es parte de lo que va delante del título.
		prefijo := linea(t.TitlePrefix)
		if strings.HasSuffix(t.TitlePrefix, " ") {
			prefijo += " "
		}
		p.di("  El título empieza por «%s».", prefijo)
	}
	orden := []string{terminalid.Nombre, "issue abrir", linea(p.args[0]), "--plantilla", linea(t.ID), "--titulo T"}
	if t.Instructions != "" {
		p.cuerpo(t.Instructions)
	}
	if len(t.Fields) == 0 {
		if t.Body != "" {
			p.di("  Texto inicial: rellénalo y mándalo con --texto-de ARCHIVO.")
			p.cuerpo(t.Body)
			orden = append(orden, "--texto-de ARCHIVO")
		}
		p.di("Para abrirlo: %s", strings.Join(orden, " "))
		return
	}
	clase := map[string]string{"input": p.tr("una línea"), "textarea": "texto largo", "dropdown": p.tr("una opción"), "checkboxes": "casillas"}
	for _, f := range t.Fields {
		que := clase[f.Type]
		if que == "" {
			que = linea(f.Type)
		}
		if f.Type == "dropdown" && f.Multiple {
			que = "varias opciones"
		}
		if f.Required {
			que += ", obligatorio"
			orden = append(orden, "--campo "+linea(f.ID)+"=…")
		} else if len(f.RequiredOptions) > 0 {
			que += p.tr(", con casillas obligatorias")
			orden = append(orden, "--campo "+linea(f.ID)+"=…")
		}
		p.di("  %s (%s): %s", linea(f.ID), que, linea(f.Label))
		if f.Description != "" {
			p.cuerpo(f.Description)
		}
		if len(f.Options) > 0 {
			p.di("      Opciones: %s", linea(strings.Join(f.Options, " | ")))
		}
		if len(f.RequiredOptions) > 0 {
			p.di("      Hay que marcar: %s", linea(strings.Join(f.RequiredOptions, " | ")))
		}
		if f.Value != "" {
			p.di("      La web trae puesto: %s", linea(f.Value))
		}
		if f.Placeholder != "" {
			p.di("      Ejemplo: %s", linea(f.Placeholder))
		}
	}
	p.di("Para abrirlo: %s", strings.Join(orden, " "))
	p.di("Pon entre comillas un valor con espacios; para marcar varias, repite --campo con el mismo id.")
}

// respuestasDeFormulario junta --campo id=valor y --campo-de id=archivo en `fields`: un texto por id, o una lista si el id
// se repitió. Cuáles existen y cuáles faltan lo dice el servidor.
func (p *peticion) respuestasDeFormulario() (map[string]any, error) {
	if len(p.repetidas["campo"])+len(p.repetidas["campo-de"]) == 0 {
		return nil, nil
	}
	if p.valores["plantilla"] == "" {
		return nil, uso("--campo va con --plantilla: las plantillas las dice «issue plantillas».")
	}
	juntas := map[string][]string{}
	for _, opcion := range []string{"campo", "campo-de"} {
		for _, par := range p.repetidas[opcion] {
			id, valor, ok := strings.Cut(par, "=")
			if id = strings.TrimSpace(id); !ok || id == "" {
				return nil, uso("--" + opcion + " se escribe id=" + map[string]string{"campo": "valor", "campo-de": "archivo"}[opcion] + ".")
			}
			if opcion == "campo-de" {
				texto, err := p.leerArchivo(valor, maxTexto)
				if err != nil {
					return nil, err
				}
				valor = texto
			}
			juntas[id] = append(juntas[id], valor)
		}
	}
	campos := map[string]any{}
	for id, valores := range juntas {
		if len(valores) == 1 {
			campos[id] = valores[0]
		} else {
			campos[id] = valores
		}
	}
	return campos, nil
}
