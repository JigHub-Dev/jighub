package terminal

// Las respuestas guardadas propias y las plantillas de respuesta de un proyecto (--proyecto) o de una organización
// (--organizacion).

import (
	"net/http"
	"net/url"
	"strings"
)

const rutaRespuestas = "/api/v1/user/saved-replies"

func ordenesPlantillasRespuesta() []orden {
	return []orden{
		{ruta: "respuestas", opts: "[--proyecto org/proyecto | --organizacion O] [--numero N] [--autor A] " + optPagina, valores: append([]string{"proyecto", "organizacion", "numero", "autor"}, paginadas...), hacer: (*peticion).respuestas,
			ayuda: "Tus respuestas guardadas (solo personas). Con --proyecto, las plantillas de ese proyecto y de su organización, con\n{autor} y {numero} puestos si los das. Con --organizacion, solo las de la organización."},
		{ruta: "respuesta crear", opts: "--titulo T " + optTexto + " [--proyecto org/proyecto | --organizacion O]", valores: append([]string{"titulo", "proyecto", "organizacion"}, conTexto...), hacer: (*peticion).respuestaCrear,
			ayuda: "Guarda una respuesta tuya o, con --proyecto, una plantilla del proyecto (pide project.settings). Admite {autor}, {yo},\n{proyecto} y {numero}. Con --organizacion, de todos sus proyectos (dueño y «ajustes de organización» marcado)."},
		{ruta: "respuesta editar", args: "<id>", opts: "[--titulo T] [" + optTexto + "] [--proyecto org/proyecto | --organizacion O]", n: 1, valores: append([]string{"titulo", "proyecto", "organizacion"}, conTexto...), hacer: (*peticion).respuestaEditar,
			ayuda: "Cambia una respuesta tuya o una plantilla del proyecto o de la organización; lo que no digas se queda."},
		{ruta: "respuesta borrar", args: "<id>", opts: "[--proyecto org/proyecto | --organizacion O]", n: 1, valores: []string{"proyecto", "organizacion"}, hacer: (*peticion).respuestaBorrar,
			ayuda: "Borra una respuesta tuya o una plantilla del proyecto o de la organización."},
	}
}

type respuestaJSON struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Body  string `json:"body"`
	Scope string `json:"scope"`
	Text  string `json:"text"`
	URL   string `json:"url"` // solo al crear una plantilla de proyecto
}

// rutaDeRespuestas es la lista sobre la que se trabaja: las propias o las plantillas de --proyecto o de --organizacion.
func (p *peticion) rutaDeRespuestas() (string, error) {
	v, ok := p.valores["proyecto"]
	if o, deOrg := p.valores["organizacion"]; deOrg {
		if ok {
			return "", uso("O --proyecto o --organizacion, no los dos.")
		}
		if o == "" || o == "." || o == ".." || strings.ContainsAny(o, "/?#%") {
			return "", uso("La organización se escribe con su nombre corto.")
		}
		return "/api/v1/orgs/" + url.PathEscape(o) + "/reply-templates", nil
	}
	if !ok {
		return rutaRespuestas, nil
	}
	if !reProyecto.MatchString(v) {
		return "", uso("El proyecto se escribe organización/proyecto.")
	}
	org, nombre, _ := strings.Cut(v, "/")
	return "/api/v1/projects/" + url.PathEscape(org) + "/" + url.PathEscape(nombre) + "/reply-templates", nil
}

func (p *peticion) rutaDeRespuesta() (string, error) {
	base, err := p.rutaDeRespuestas()
	if err != nil {
		return "", err
	}
	id := strings.TrimSpace(p.args[0])
	if id == "" || id == "." || id == ".." {
		return "", uso("El id es el que da «respuestas».")
	}
	return base + "/" + url.PathEscape(id), nil
}

func (p *peticion) pintarRespuestaGuardada(x respuestaJSON) {
	de := map[string]string{"project": "del proyecto", "organization": p.tr("de la organización")}[x.Scope]
	p.di("%s", partes(linea(x.ID), linea(x.Title), de))
}

func (p *peticion) respuestas() error {
	base, err := p.rutaDeRespuestas()
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	if n := p.valores["numero"]; n != "" {
		q.Set("number", strings.TrimPrefix(n, "#"))
	}
	if a := p.valores["autor"]; a != "" {
		q.Set("author", strings.TrimPrefix(a, "@"))
	}
	return leer(p, base, q, func(d struct {
		Data []respuestaJSON `json:"data"`
		Next string          `json:"next_cursor"`
	}) {
		if len(d.Data) == 0 {
			p.di("No hay ninguna.")
		}
		for _, x := range d.Data {
			p.pintarRespuestaGuardada(x)
			texto := x.Text
			if texto == "" {
				texto = x.Body
			}
			for _, l := range strings.Split(texto, "\n") {
				p.di("    %s", limpiar(l))
			}
		}
		if d.Next != "" {
			p.di("Hay más: --cursor %s", linea(d.Next))
		}
	})
}

func (p *peticion) respuestaCrear() error {
	base, err := p.rutaDeRespuestas()
	if err != nil {
		return err
	}
	titulo, err := p.texto("titulo", true)
	if err != nil {
		return err
	}
	texto, err := p.texto("texto", true)
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPost, base, nil, map[string]any{"title": titulo, "body": texto}, func(x respuestaJSON) {
		p.di("Guardada.")
		if x.URL != "" {
			p.di("%s", linea(x.URL))
		}
		p.pintarRespuestaGuardada(x)
		if proyecto, ok := p.valores["proyecto"]; ok {
			p.paraDeshacer("respuesta borrar", x.ID, "--proyecto", proyecto)
		} else if org, ok := p.valores["organizacion"]; ok {
			p.paraDeshacer("respuesta borrar", x.ID, "--organizacion", org)
		} else {
			p.paraDeshacer("respuesta borrar", x.ID)
		}
	})
}

func (p *peticion) respuestaEditar() error {
	ruta, err := p.rutaDeRespuesta()
	if err != nil {
		return err
	}
	cuerpo := map[string]any{}
	if t, ok := p.valores["titulo"]; ok {
		cuerpo["title"] = t
	}
	texto, err := p.texto("texto", false)
	if err != nil {
		return err
	}
	if texto != "" {
		cuerpo["body"] = texto
	}
	if len(cuerpo) == 0 {
		return uso("Di qué cambiar: --titulo, --texto o --texto-de.")
	}
	return hecho(p, http.MethodPatch, ruta, nil, cuerpo, func(x respuestaJSON) {
		p.di("Cambiada.")
		p.pintarRespuestaGuardada(x)
	})
}

func (p *peticion) respuestaBorrar() error {
	ruta, err := p.rutaDeRespuesta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodDelete, ruta, nil, nil, func(struct{}) { p.di("Borrada.") })
}
