package terminal

// Borrar un comentario propio. Que sea tuyo lo comprueba el servidor.

import "net/http"

func ordenesBorrarComentario() []orden {
	const ayuda = "Borra un comentario tuyo: queda marcado y su texto en el historial; no se puede deshacer. Con --visto (la marca de «comentario ver») no se borra si el texto ya es otro. El id lo enseña "
	return []orden{
		{ruta: "issue comentario borrar", args: "<org/proyecto> <número> <id>", opts: "[--visto M]", n: 3, valores: []string{"visto"}, hacer: (*peticion).issueComentarioBorrar, ayuda: ayuda + "«issue ver»."},
		{ruta: "propuesta comentario borrar", args: "<org/proyecto> <número> <id>", opts: "[--visto M]", n: 3, valores: []string{"visto"}, hacer: (*peticion).propuestaComentarioBorrar, ayuda: ayuda + "«propuesta comentarios»."},
		{ruta: "cambio comentario borrar", args: "<org/proyecto> <@N> <id>", opts: "[--visto M]", n: 3, valores: []string{"visto"}, hacer: (*peticion).cambioComentarioBorrar, ayuda: ayuda + "«cambio comentarios»."},
		{ruta: "discusion comentario borrar", args: "<org/proyecto> <número> <id>", opts: "[--visto M]", n: 3, valores: []string{"visto"}, hacer: (*peticion).discusionComentarioBorrar,
			ayuda: "Borra un comentario tuyo de una discusión: queda marcado y su texto en el historial; no se puede deshacer. Con --visto, solo si el texto sigue siendo el que viste."},
	}
}

// borrarComentario borra; con --visto, solo si el texto sigue siendo el de esa marca. ver es la orden que la enseña.
func (p *peticion) borrarComentario(ver string, donde func() (string, error)) error {
	ruta, err := donde()
	if err != nil {
		return err
	}
	id, err := p.idArg(2)
	if err != nil {
		return err
	}
	done := func(struct{}) { p.di("Comentario borrado.") }
	if _, dada := p.valores["visto"]; dada {
		return escribirSiSigue(p, http.MethodDelete, ruta+"/comments/"+id, struct{}{}, "", ver, done)
	}
	return hecho(p, http.MethodDelete, ruta+"/comments/"+id, nil, nil, done)
}

func (p *peticion) issueComentarioBorrar() error {
	return p.borrarComentario("issue comentario ver", p.issueRuta)
}

func (p *peticion) propuestaComentarioBorrar() error {
	return p.borrarComentario("propuesta comentario ver", p.propuestaRuta)
}

func (p *peticion) cambioComentarioBorrar() error {
	return p.borrarComentario("cambio comentario ver", p.cambioRuta)
}

func (p *peticion) discusionComentarioBorrar() error {
	return p.borrarComentario("discusion comentario ver", func() (string, error) {
		base, err := p.proyecto(0)
		if err != nil {
			return "", err
		}
		n, err := p.numeroArg(1)
		return base + "/discussions/" + n, err
	})
}
