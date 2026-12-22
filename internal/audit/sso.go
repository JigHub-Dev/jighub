package audit

// Acciones del inicio de sesión único (SSO). Los nombres son estables: los consumen la API, los webhooks y las búsquedas.
const (
	SSOConnectionCreated     = "sso.connection.created"
	SSOConnectionUpdated     = "sso.connection.updated"
	SSOConnectionTested      = "sso.connection.tested"
	SSOConnectionActivated   = "sso.connection.activated"
	SSOConnectionDeactivated = "sso.connection.deactivated"
	SSOConnectionDeleted     = "sso.connection.deleted"
	SSORequired              = "sso.required.enabled"
	SSONotRequired           = "sso.required.disabled"
	SSODomainAdded           = "sso.domain.added"
	SSODomainVerified        = "sso.domain.verified"
	SSODomainRemoved         = "sso.domain.removed"
	SSOLogin                 = "sso.login"        // una persona entró por una conexión
	SSOLoginFailed           = "sso.login.failed" // la entrada se rechazó (dominio, estado, id_token…)
	SSOJIT                   = "sso.jit"          // alta de una cuenta o de una pertenencia al primer acceso
	SSOLinked                = "sso.identity.linked"
	SSOSAMLKeyPrepared       = "sso.saml.key.prepared"  // se preparó un certificado nuevo del SP (rotación)
	SSOSAMLKeyActivated      = "sso.saml.key.activated" // el certificado nuevo pasó a ser el actual
	SSOSAMLKeyDiscarded      = "sso.saml.key.discarded"
	SSOEntryKeyRotated       = "sso.entry_key.rotated" // la dirección de entrada anterior dejó de valer
)
