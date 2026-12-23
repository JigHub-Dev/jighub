package vbase

// Welcome es el saludo listo para pintar.
type Welcome struct {
	HTML     string // markdown ya convertido a HTML seguro
	From     string // org/perfil si se hereda; vacío si es del proyecto
	FromHref string
	Sent     bool // ya abrió algo: es un agradecimiento
}
