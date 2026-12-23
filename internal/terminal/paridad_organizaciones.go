package terminal

// Si sales en la página de una organización: se cambiaba con «organizacion mostrarme» y «ocultarme», pero no se podía leer.

func ordenesPertenencia() []orden {
	return []orden{{ruta: "organizacion pertenencia", args: "<organización>", n: 1, hacer: (*peticion).organizacionPertenencia,
		ayuda: "Si sales en la página de una organización de la que eres miembro."}}
}

func (p *peticion) organizacionPertenencia() error {
	ruta, err := p.rutaOrg("/membership")
	if err != nil {
		return err
	}
	return leer(p, ruta, nil, func(v struct {
		Org    string `json:"org"`
		Listed bool   `json:"listed"`
	}) {
		if v.Listed {
			p.di("Sales en la página de %s.", linea(v.Org))
		} else {
			p.di("No sales en la página de %s.", linea(v.Org))
		}
	})
}
