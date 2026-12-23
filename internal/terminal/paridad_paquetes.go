package terminal

// De cuántas versiones conservar, jh solo lleva el lado que no borra nada: conservarlas todas. Un tope retira para siempre las
// que sobren y va en la web.

import "net/http"

func ordenesPaqueteConservar() []orden {
	return []orden{{ruta: "paquete conservar-todas", args: argsPaquete, n: 3, hacer: (*peticion).paqueteConservarTodas,
		ayuda: "Quita el tope de versiones de un paquete: desde ahora se conservan todas. Pide administrar el proyecto y poder publicar el\npaquete."}}
}

func (p *peticion) paqueteConservarTodas() error {
	ruta, err := p.rutaPaquete()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPatch, ruta, nil, map[string]int{"keep_versions": 0}, func(x paqueteJSON) {
		p.di("%s conserva todas las versiones.", linea(x.Name))
	})
}
