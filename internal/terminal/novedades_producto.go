package terminal

// «documentacion novedades»: lo que trae la versión, la página /ayuda/novedades. No es «novedades», que son los comentarios
// nuevos de una conversación.

func ordenNovedadesDeVersion() orden {
	return orden{ruta: "documentacion novedades", hacer: (*peticion).documentacionNovedades,
		ayuda: "Lo que trae la versión de jighub de esta instalación, por áreas: qué puedes hacer ahora que antes no. Es la página /ayuda/novedades."}
}

func (p *peticion) documentacionNovedades() error {
	p.args = []string{"novedades"}
	return p.documentacionVer()
}
