package terminal

// Crear una organización: POST /api/v1/orgs.

import (
	"net/http"

	"jighub/internal/terminalid"
)

var ordenOrgCrear = orden{ruta: "organizacion crear", args: "<nombre-corto>", opts: "[--nombre N] [--publica]", n: 1,
	valores: []string{"nombre"}, marcas: []string{"publica"}, hacer: (*peticion).organizacionCrear,
	ayuda: "Crea una organización de la que quedas como dueño; nace privada salvo --publica.\n" +
		"Pide marcar «crear organizaciones» al aprobar la terminal (jh entrar) o al crear el token. Un agente no puede."}

func (p *peticion) organizacionCrear() error {
	cuerpo := map[string]any{"slug": p.args[0], "name": p.valores["nombre"], "private": !p.marcas["publica"]}
	return hecho(p, http.MethodPost, "/api/v1/orgs", nil, cuerpo, func(o struct {
		Slug string `json:"slug"`
		URL  string `json:"url"`
	}) {
		p.di("Organización creada: %s.", linea(o.Slug))
		if o.URL != "" {
			p.di("%s", linea(o.URL))
			p.di("Su primer proyecto: %s proyecto crear %s/<nombre>", terminalid.Nombre, linea(o.Slug))
		}
	})
}
