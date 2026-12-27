package terminal

// Hacer pública o privada una organización: PUT /api/v1/orgs/{org}/visibility. Valida y da permiso el servidor.

import (
	"net/http"
	"net/url"
	"strings"
)

func ordenesVisibilidadOrg() []orden {
	return []orden{
		{ruta: "organizacion visibilidad", args: "<org> <publica|privada>", n: 2, hacer: (*peticion).orgVisibilidad,
			ayuda: "Hace pública o privada la organización. Pide marcar «visibilidad de la organización» al aprobar la terminal (jh entrar) o al crear el token, y que tú (o quien responde por el agente) seas dueño."},
	}
}

func (p *peticion) orgVisibilidad() error {
	if !reOrg.MatchString(p.args[0]) {
		return uso("La organización se escribe por su nombre corto.")
	}
	private := false
	switch strings.ToLower(p.args[1]) {
	case "publica", "pública", "public":
	case "privada", "private":
		private = true
	default:
		return uso("Di «publica» o «privada».")
	}
	return hecho(p, http.MethodPut, "/api/v1/orgs/"+url.PathEscape(p.args[0])+"/visibility", nil, map[string]any{"private": private}, func(x struct {
		Private  bool     `json:"private"`
		Blockers []string `json:"blockers"`
	}) {
		if len(x.Blockers) > 0 {
			p.di("No se ha cambiado nada. Antes hay que resolver:")
			for _, b := range x.Blockers {
				p.di("  %s", linea(b))
			}
			return
		}
		if x.Private {
			p.di("La organización ahora es privada.")
			return
		}
		p.di("La organización ahora es pública.")
	})
}
