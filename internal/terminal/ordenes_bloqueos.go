package terminal

// Bloqueos personales: a quién tienes bloqueado, bloquear y desbloquear.

import (
	"net/http"
	"net/url"
	"strings"
	"time"
)

const rutaBloqueos = "/api/v1/user/blocks"

func ordenesBloqueos() []orden {
	return []orden{
		{ruta: "bloqueados", hacer: (*peticion).bloqueados,
			ayuda: "A quién tienes bloqueado. Los bloqueos son de una persona: marca «bloqueos» al aprobar la terminal (jh entrar)."},
		{ruta: "bloquear", args: "<cuenta>", n: 1, hacer: (*peticion).bloquear,
			ayuda: "Bloquea a una cuenta, a quien responde por ella y a sus agentes, y dejáis de seguiros. Solo una persona."},
		{ruta: "desbloquear", args: "<cuenta>", n: 1, hacer: (*peticion).desbloquear,
			ayuda: "Quita un bloqueo de los que enseña «bloqueados». Los seguimientos no vuelven solos."},
	}
}

func (p *peticion) bloqueados() error {
	return leer(p, rutaBloqueos, nil, func(d struct {
		Blocks []struct {
			Handle      string    `json:"handle"`
			DisplayName string    `json:"display_name"`
			Kind        string    `json:"kind"`
			BlockedAt   time.Time `json:"blocked_at"`
		} `json:"blocks"`
	}) {
		if len(d.Blocks) == 0 {
			p.di("No tienes a nadie bloqueado.")
		}
		for _, x := range d.Blocks {
			p.di("@%s: %s, desde %s", linea(x.Handle), linea(x.DisplayName), fecha(x.BlockedAt))
		}
	})
}

func (p *peticion) ponerBloqueo(metodo, hecha string) error {
	cuenta := strings.TrimPrefix(p.args[0], "@")
	return hecho(p, metodo, rutaBloqueos+"/"+url.PathEscape(cuenta), nil, nil, func(x struct {
		Handle string `json:"handle"`
	}) {
		p.di("%s @%s.", hecha, linea(x.Handle))
	})
}

func (p *peticion) bloquear() error { return p.ponerBloqueo(http.MethodPut, "Bloqueaste a") }

func (p *peticion) desbloquear() error { return p.ponerBloqueo(http.MethodDelete, "Desbloqueaste a") }
