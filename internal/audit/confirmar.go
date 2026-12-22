package audit

// Acciones de «confirma que eres tú» antes de un cambio sensible. Los nombres son estables.
const (
	Confirmed     = "auth.confirm"
	ConfirmFailed = "auth.confirm.failed"
)
