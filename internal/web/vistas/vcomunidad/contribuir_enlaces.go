package vcomunidad

// ContribLinks son los enlaces que acompañan al formulario de un issue. Lo que el proyecto no tiene queda vacío.
type ContribLinks struct {
	Guide   string // la guía para contribuir
	Conduct string // el código de conducta
	Support string // dónde pedir ayuda (SUPPORT.md)
	Report  string // el formulario privado de fallos de seguridad; vacío para quien no puede usarlo (un agente)
}
