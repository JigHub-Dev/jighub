package terminal

// Salir de un proyecto: DELETE /api/v1/projects/{org}/{project}/membership.

import "net/http"

var ordenProyectoDejar = orden{ruta: "proyecto dejar", args: "<org/proyecto>", n: 1, hacer: (*peticion).proyectoDejar,
	ayuda: "Te quitas el acceso que tienes a tu nombre en un proyecto; para volver tiene que dártelo otra persona. Hazlo solo si te lo pidieron.\n" +
		"Pide marcar «salir de proyectos» al aprobar la terminal (jh entrar) o al crear el token. Un agente no puede."}

func (p *peticion) proyectoDejar() error {
	ruta, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return hecho(p, http.MethodDelete, ruta+"/membership", nil, nil, func(struct{}) { p.di("Saliste de %s.", linea(p.args[0])) })
}
