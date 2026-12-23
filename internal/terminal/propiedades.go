package terminal

import (
	"net/http"
	"net/url"
	"strings"
)

// rutaOrg es la ruta de la organización del primer argumento, acabada en resto.
func (p *peticion) rutaOrg(resto string) (string, error) {
	if s := p.args[0]; s == "" || s == "." || s == ".." || strings.ContainsAny(s, "/?#%") {
		return "", uso("La organización se escribe con su nombre corto.")
	}
	return "/api/v1/orgs/" + url.PathEscape(p.args[0]) + resto, nil
}

type propiedad struct {
	Name     string   `json:"name"`
	Type     string   `json:"type"`
	Options  []string `json:"options,omitempty"`
	Required bool     `json:"required"`
	Default  string   `json:"default,omitempty"`
}

func (p *peticion) propiedadCuerpo(nombre string) propiedad {
	out := propiedad{Name: nombre, Type: "text", Required: p.marcas["obligatoria"], Default: p.valores["omision"]}
	if v := p.valores["valores"]; v != "" {
		out.Type, out.Options = "list", strings.Split(v, ",")
	}
	return out
}

func (p *peticion) propiedadLista() error {
	ruta, err := p.rutaOrg("/properties")
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	return lista(p, ruta, q, "No hay propiedades.", func(x propiedad) {
		obligatoria := ""
		if x.Required {
			obligatoria = "obligatoria"
		}
		p.di("%s", partes(linea(x.Name), linea(x.Type), linea(strings.Join(x.Options, ",")), obligatoria, linea(x.Default)))
	})
}

func (p *peticion) propiedadCrear() error {
	ruta, err := p.rutaOrg("/properties")
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPost, ruta, nil, p.propiedadCuerpo(p.args[1]), func(struct{}) { p.di("Creada.") })
}

func (p *peticion) propiedadEditar() error {
	ruta, err := p.rutaOrg("/properties/" + url.PathEscape(p.args[1]))
	if err != nil {
		return err
	}
	nombre := p.args[1]
	if v := p.valores["nombre"]; v != "" {
		nombre = v
	}
	return hecho(p, http.MethodPut, ruta, nil, p.propiedadCuerpo(nombre), func(struct{}) { p.di("Cambiada.") })
}

func (p *peticion) propiedadBorrar() error {
	ruta, err := p.rutaOrg("/properties/" + url.PathEscape(p.args[1]))
	if err != nil {
		return err
	}
	return hecho(p, http.MethodDelete, ruta, nil, nil, func(struct{}) { p.di("Borrada, con sus valores.") })
}

func (p *peticion) propiedadPoner() error {
	ruta, err := p.rutaOrg("/property-values")
	if err != nil {
		return err
	}
	nombre, valor, ok := strings.Cut(p.args[1], "=")
	if !ok || nombre == "" {
		return uso("Se escribe nombre=valor (nombre= lo quita).")
	}
	cuerpo := map[string]any{"projects": strings.Split(p.args[2], ","), "properties": map[string]string{nombre: valor}}
	return hecho(p, http.MethodPatch, ruta, nil, cuerpo, func(rows []struct {
		Project string `json:"project"`
	}) {
		for _, r := range rows {
			p.di("%s  puesta", linea(r.Project))
		}
	})
}

func (p *peticion) propiedadBuscar() error {
	ruta, err := p.rutaOrg("/projects")
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	for _, f := range p.args[1:2] {
		nombre, valor, ok := strings.Cut(f, "=")
		if !ok || nombre == "" {
			return uso("Se escribe nombre=valor (nombre= busca los que no la tienen).")
		}
		q.Add("property", nombre+":"+valor)
	}
	return lista(p, ruta, q, "Ningún proyecto.", func(x struct {
		Slug        string `json:"slug"`
		Description string `json:"description"`
	}) {
		p.di("%s", partes(linea(x.Slug), linea(x.Description)))
	})
}
