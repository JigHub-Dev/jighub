package terminal

// Salir de una organización: DELETE /api/v1/orgs/{org}/membership.

import "net/http"

var ordenOrgSalir = orden{ruta: "organizacion salir", args: "<organización>", n: 1, hacer: (*peticion).organizacionSalir,
	ayuda: "Sales tú de una organización en la que no eres dueño; para volver hace falta otra invitación. Hazlo solo si te lo pidieron.\n" +
		"Pide marcar «salir de organizaciones» al aprobar la terminal (jh entrar) o al crear el token. Un agente no puede."}

func (p *peticion) organizacionSalir() error {
	ruta, err := p.rutaOrg("/membership")
	if err != nil {
		return err
	}
	return hecho(p, http.MethodDelete, ruta, nil, nil, func(struct{}) { p.di("Saliste de %s.", linea(p.args[0])) })
}
