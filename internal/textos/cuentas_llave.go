package textos

import "jighub/internal/idioma"

// Passkeys, segundo factor y códigos de recuperación.
var (
	CuentasLlaveSeguir        = t("Continue to where you were going", "Continuar adonde ibas")
	CuentasLlaveCodigoGastado = idioma.NuevoPlural("You used a recovery code, which no longer works. You have %s left.", "You used a recovery code, which no longer works. You have %s left.", "Usaste un código de recuperación, que ya no sirve. Te queda %s.", "Usaste un código de recuperación, que ya no sirve. Te quedan %s.")
	CuentasLlaveSinCodigos    = t("You used your last recovery code. Generate new ones now.", "Usaste tu último código de recuperación. Genera otros ahora.")
	CuentasLlaveIrADosPasos   = t("Go to two-step verification", "Ir a la verificación en dos pasos")
)
