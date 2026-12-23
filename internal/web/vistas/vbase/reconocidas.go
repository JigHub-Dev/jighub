package vbase

// CreditLine es una línea de «Ayuda reconocida» de un perfil.
type CreditLine struct {
	Project string // org/proyecto
	Href    string // la página donde sale y donde se quita
	Kinds   string
}
