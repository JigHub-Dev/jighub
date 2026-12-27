package terminal

// Pedir acceso a un proyecto: /api/v1/projects/{org}/{project}/access-requests. Se contesta en la web.

import (
	"net/http"
	"time"
)

var (
	ordenPedirAcceso = orden{ruta: "proyecto pedir-acceso", args: "<org/proyecto> <reader|contributor|maintainer>", opts: "[--nota T]", n: 2, valores: []string{"nota"},
		hacer: (*peticion).pedirAcceso, ayuda: "Pides para ti un rol en un proyecto que puedes ver, o que te renueven el que caduca en menos de 30 días; lo contesta su dueño en la web. Un agente no puede."}
	ordenPedirAccesoRetirar = orden{ruta: "proyecto pedir-acceso-retirar", args: "<org/proyecto>", n: 1, hacer: (*peticion).pedirAccesoRetirar,
		ayuda: "Retira tu petición de acceso pendiente."}
	ordenPeticionesDeAcceso = orden{ruta: "proyecto peticiones-de-acceso", args: "<org/proyecto>", n: 1, hacer: (*peticion).peticionesDeAcceso,
		ayuda: "Quién espera que le den acceso, para quien mantiene el proyecto. Se acepta o se rechaza en la web."}
)

func (p *peticion) rutaPeticiones() (string, error) {
	ruta, err := p.proyecto(0)
	return ruta + "/access-requests", err
}

func (p *peticion) pedirAcceso() error {
	ruta, err := p.rutaPeticiones()
	if err != nil {
		return err
	}
	cuerpo := map[string]any{"role": p.args[1]}
	if nota := p.valores["nota"]; nota != "" {
		cuerpo["note"] = nota
	}
	return hecho(p, http.MethodPost, ruta, nil, cuerpo, func(struct{}) { p.di("Pediste acceso a %s.", linea(p.args[0])) })
}

func (p *peticion) pedirAccesoRetirar() error {
	ruta, err := p.rutaPeticiones()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodDelete, ruta, nil, nil, func(struct{}) { p.di("Petición retirada.") })
}

func (p *peticion) peticionesDeAcceso() error {
	ruta, err := p.rutaPeticiones()
	if err != nil {
		return err
	}
	return leer(p, ruta, nil, func(rows []struct {
		Account     string     `json:"account"`
		Role        string     `json:"role"`
		Note        string     `json:"note"`
		CreatedAt   time.Time  `json:"created_at"`
		RenewsUntil *time.Time `json:"renews_until"`
	}) {
		if len(rows) == 0 {
			p.di("No hay peticiones esperando.")
		}
		for _, x := range rows {
			renueva := ""
			if x.RenewsUntil != nil {
				renueva = p.tr("renueva el que caduca ") + fecha(*x.RenewsUntil)
			}
			p.di("%s", partes("@"+linea(x.Account), p.enClaroRol(x.Role), fecha(x.CreatedAt), renueva, linea(x.Note)))
		}
	})
}
