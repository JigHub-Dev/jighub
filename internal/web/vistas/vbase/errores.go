package vbase

// ErrVM es el dato de la página de error: qué pasó, qué hacer y por dónde salir.
type ErrVM struct {
	Page
	Code      int
	Head      string
	Detail    string
	Back      string // sin sesión en un 404: la dirección a la que «Entrar» vuelve (volver.go); con SesionSinLeer, la de «Volver»
	ProjHref  string // el proyecto visible dentro del que está la ruta, para volver a él
	ProjName  string
	RequestID string // en un 5xx: el identificador con que el fallo sale en el registro del servidor
	Tech      string // detalle técnico, solo para quien administra la instalación
	Retry     bool   // la página se vuelve a pedir sola (shell.js, data-recargar)
	// Links son los sitios a los que seguir desde un «no está» (ruta_perdida.go).
	Links []ErrLink
}
