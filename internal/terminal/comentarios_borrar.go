package terminal

// Borrar un comentario propio. Que sea tuyo lo comprueba el servidor.

import "net/http"

func ordenesBorrarComentario() []orden {
	const ayuda = "Borra un comentario tuyo: queda marcado y su texto en el historial; no se puede deshacer. El id lo enseña "
	return []orden{
		{ruta: "issue comentario borrar", args: "<org/proyecto> <número> <id>", n: 3, hacer: (*peticion).issueComentarioBorrar, ayuda: ayuda + "«issue ver»."},
		{ruta: "propuesta comentario borrar", args: "<org/proyecto> <número> <id>", n: 3, hacer: (*peticion).propuestaComentarioBorrar, ayuda: ayuda + "«propuesta comentarios»."},
		{ruta: "cambio comentario borrar", args: "<org/proyecto> <@N> <id>", n: 3, hacer: (*peticion).cambioComentarioBorrar, ayuda: ayuda + "«cambio comentarios»."},
		{ruta: "discusion comentario borrar", args: "<org/proyecto> <número> <id>", n: 3, hacer: (*peticion).discusionComentarioBorrar,
			ayuda: "Borra un comentario tuyo de una discusión: queda marcado y su texto en el historial; no se puede deshacer."},
	}
}

func (p *peticion) borrarComentario(donde func() (string, error)) error {
	ruta, err := donde()
	if err != nil {
		return err
	}
	id, err := p.idArg(2)
	if err != nil {
		return err
	}
	return hecho(p, http.MethodDelete, ruta+"/comments/"+id, nil, nil, func(struct{}) { p.di("Comentario borrado.") })
}

func (p *peticion) issueComentarioBorrar() error { return p.borrarComentario(p.issueRuta) }

func (p *peticion) propuestaComentarioBorrar() error { return p.borrarComentario(p.propuestaRuta) }

func (p *peticion) cambioComentarioBorrar() error { return p.borrarComentario(p.cambioRuta) }

func (p *peticion) discusionComentarioBorrar() error {
	return p.borrarComentario(func() (string, error) {
		base, err := p.proyecto(0)
		if err != nil {
			return "", err
		}
		n, err := p.numeroArg(1)
		return base + "/discussions/" + n, err
	})
}
