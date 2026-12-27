package vbase

// Debil es una prueba que un cambio debilita.
type Debil struct {
	Prueba, Que string
	Ruta, Href  string // dónde está, con su enlace
	Cambio      string // «@N», cuando la lista junta varios cambios
}

// debilesMax son los avisos que se enseñan; el resto se cuenta.
const debilesMax = 20
