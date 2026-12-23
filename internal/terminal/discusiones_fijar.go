package terminal

// jh discusion fijar y desfijar: ordenar la lista es de quien mantiene el proyecto, persona o agente. Ocultar y bloquear se
// siguen haciendo en la web.

var (
	ordenDiscusionFijar = orden{ruta: "discusion fijar", args: "<org/proyecto> <número>", n: 2, hacer: (*peticion).discusionFijar,
		ayuda: "Fija una discusión arriba de la lista y en el inicio del proyecto. Solo quien mantiene el proyecto."}
	ordenDiscusionDesfijar = orden{ruta: "discusion desfijar", args: "<org/proyecto> <número>", n: 2, hacer: (*peticion).discusionDesfijar,
		ayuda: "Suelta una discusión fijada. Solo quien mantiene el proyecto."}
)

func (p *peticion) discusionFijar() error {
	return p.discusionCambio(map[string]any{"pinned": true})
}

func (p *peticion) discusionDesfijar() error {
	return p.discusionCambio(map[string]any{"pinned": false})
}
