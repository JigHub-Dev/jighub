package terminal

// De cuántas versiones conservar, jh solo lleva el lado que no quita nada: conservarlas todas. Un tope va en la web: al
// guardarlo, una persona retira para siempre las que sobren en ese momento; las que sobren al publicar van a «quitado».

import "net/http"

func ordenesPaqueteConservar() []orden {
	return []orden{{ruta: "paquete conservar-todas", args: argsPaquete, n: 3, hacer: (*peticion).paqueteConservarTodas,
		ayuda: "Quita el tope de versiones de un paquete: desde ahora se conservan todas. Pide administrar el proyecto y poder publicar el\npaquete. Con tope, lo que sobra al publicar no se borra: va a «quitado», de donde se restaura."}}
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
