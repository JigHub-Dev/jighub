package vcodigo

// DefHit es una definición de lo buscado.
type DefHit struct {
	Kind string // «función», «tipo»…
	At   string // ruta:línea
	Href string
}
