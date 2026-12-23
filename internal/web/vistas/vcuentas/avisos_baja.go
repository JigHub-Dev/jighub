package vcuentas

// UnsubscribeVM es la página de la baja.
type UnsubscribeVM struct {
	Token  string
	Handle string
	Label  string // «respuestas», «todos los avisos»…
	Done   bool
}
