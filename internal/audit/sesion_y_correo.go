package audit

// Políticas de organización «duración máxima de la sesión» y «correo solo a los dominios verificados».
const (
	OrgSessionLimitSet = "org.session_limit.set"
	OrgSessionLimitOff = "org.session_limit.disabled"
	OrgMailDomainOn    = "org.mail_domain.required"
	OrgMailDomainOff   = "org.mail_domain.disabled"
)
