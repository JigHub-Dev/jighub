package terminal

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

var reOrg = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// enteros pone en cuerpo, como número, las opciones que se hayan dado.
func (p *peticion) enteros(cuerpo map[string]any, pares ...[2]string) error {
	for _, par := range pares {
		if v, ok := p.valores[par[0]]; ok {
			n, err := numero(v, "--"+par[0])
			if err != nil {
				return err
			}
			cuerpo[par[1]] = n
		}
	}
	return nil
}

// dados pone en cuerpo las opciones que se hayan dado.
func (p *peticion) dados(cuerpo map[string]any, pares ...[2]string) {
	for _, par := range pares {
		if v, ok := p.valores[par[0]]; ok {
			cuerpo[par[1]] = v
		}
	}
}

func separados(s string) []string {
	out := []string{}
	for _, x := range strings.Split(s, ",") {
		if x = strings.TrimSpace(x); x != "" {
			out = append(out, x)
		}
	}
	return out
}

// ---- lo que una organización pone a sus proyectos ----

const pideOrgDefaults = "Pide marcar «ajustes de organización» al aprobar la terminal (jh entrar) o al crear el token, y que tú (o quien\nresponde por el agente) seas dueño."

var (
	ordenOrgProyectosNuevos = orden{ruta: "organizacion proyectos-nuevos", args: "<organización>", opts: "[--visibilidad private|internal|public] [--apagadas issues,wiki,discussions|ninguna]", n: 1,
		valores: []string{"visibilidad", "apagadas"}, hacer: (*peticion).orgProyectosNuevos,
		ayuda: "Con qué nacen los proyectos nuevos; con opciones, lo cambia (solo lo que digas). Las etiquetas, por la API o la web.\n" + pideOrgDefaults}
	ordenOrgDiscusiones = orden{ruta: "organizacion discusiones", args: "<organización> <proyecto|ninguno>", n: 2, hacer: (*peticion).orgDiscusiones,
		ayuda: "Elige de qué proyecto salen las discusiones de la organización, o las quita. " + pideOrgDefaults}
)

type proyectosNuevosJSON struct {
	Visibility string `json:"visibility"`
	Labels     []struct {
		Name string `json:"name"`
	} `json:"labels"`
	SectionsOff []string `json:"sections_off"`
}

func (p *peticion) orgBase() (string, error) {
	if !reOrg.MatchString(p.args[0]) {
		return "", uso("La organización se escribe por su nombre corto.")
	}
	return "/api/v1/orgs/" + url.PathEscape(p.args[0]), nil
}

func (p *peticion) pintaProyectosNuevos(x proyectosNuevosJSON) {
	nombres := []string{}
	for _, l := range x.Labels {
		nombres = append(nombres, l.Name)
	}
	p.di("visibilidad: %s", p.enClaroVisibilidad(x.Visibility))
	p.di("etiquetas: %s", linea(strings.Join(nombres, ", ")))
	p.di("secciones apagadas: %s", linea(strings.Join(x.SectionsOff, ", ")))
}

func (p *peticion) orgProyectosNuevos() error {
	base, err := p.orgBase()
	if err != nil {
		return err
	}
	cuerpo := map[string]any{}
	if v := p.valores["visibilidad"]; v != "" {
		cuerpo["visibility"] = v
	}
	if v := p.valores["apagadas"]; v != "" {
		lista := []string{}
		if v != "ninguna" {
			lista = strings.Split(v, ",")
		}
		cuerpo["sections_off"] = lista
	}
	if len(cuerpo) == 0 {
		return leer(p, base+"/new-projects", nil, p.pintaProyectosNuevos)
	}
	return hecho(p, http.MethodPut, base+"/new-projects", nil, cuerpo, p.pintaProyectosNuevos)
}

func (p *peticion) orgDiscusiones() error {
	base, err := p.orgBase()
	if err != nil {
		return err
	}
	proyecto := p.args[1]
	if proyecto == "ninguno" {
		proyecto = ""
	}
	return hecho(p, http.MethodPut, base+"/discussions-project", nil, map[string]any{"project": proyecto}, func(struct{}) {
		p.di("Hecho.")
	})
}
