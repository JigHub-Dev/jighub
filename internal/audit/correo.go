package audit

// Cambios de la dirección de correo de una cuenta. Pedir el cambio y aplicarlo avisan a la persona (internal/notify).
const (
	AccountEmailChangeRequested = "account.email.change_requested"
	AccountEmailChanged         = "account.email.changed"
	AccountEmailChangeCancelled = "account.email.change_cancelled"
)
