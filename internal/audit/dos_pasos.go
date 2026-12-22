package audit

// Acciones de la verificación en dos pasos y de la política de organización. Los nombres son estables.
const (
	TOTPEnabled              = "auth.totp.enabled"
	TOTPDisabled             = "auth.totp.disabled"
	TOTPFailed               = "auth.totp.failed"
	TOTPLocked               = "auth.totp.locked"       // primer bloqueo del día: avisa a la cuenta
	TOTPLockedQuiet          = "auth.totp.locked_quiet" // los demás: sin aviso
	RecoveryCodeUsed         = "auth.recovery_code.used"
	RecoveryCodesRegenerated = "auth.recovery_codes.regenerated"
	SecondFactorRequired     = "auth.2fa.required"
	SecondFactorPassed       = "auth.2fa.passed"
	OrgStrongAuthOn          = "org.strong_auth.enabled"
	OrgStrongAuthOff         = "org.strong_auth.disabled"
)
