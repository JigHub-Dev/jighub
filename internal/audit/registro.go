package audit

// RecoveryLinkCreated: quien opera la instalación emitió, desde la línea de comandos, un enlace que abre sesión en una cuenta.
const RecoveryLinkCreated = "auth.recovery_link.created"

// AccountLoginFailed: falló una entrada que se sabe de qué cuenta era (auth/entrada_fallida.go). Va en su registro de
// seguridad; es suyo, sin organización ni actor.
const AccountLoginFailed = "account.login.failed"
