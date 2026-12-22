package audit

// Acciones del servidor OAuth 2.1 (internal/oauthsrv). Los nombres son estables. Nunca llevan secretos: ni códigos, ni tokens, ni
// secretos de cliente; solo identificadores de la aplicación y de la autorización.
const (
	OAuthAppCreated          = "oauth.app.created"
	OAuthAppUpdated          = "oauth.app.updated"
	OAuthAppDeleted          = "oauth.app.deleted"
	OAuthAppSecretRotated    = "oauth.app.secret_rotated"
	OAuthAppRegistered       = "oauth.app.registered" // registro dinámico (RFC 7591)
	OAuthRegistrationChanged = "oauth.registration.changed"
	OAuthGrantCreated        = "oauth.grant.created"
	OAuthGrantDenied         = "oauth.grant.denied" // la persona rechazó la pantalla de consentimiento
	OAuthGrantRevoked        = "oauth.grant.revoked"
	OAuthGrantBlocked        = "oauth.grant.blocked" // la política de una organización no aprobó la aplicación
	OAuthTokenRevoked        = "oauth.token.revoked"
	OAuthTokenReuse          = "oauth.token.reuse_detected" // un código o un token de refresco usado otra vez: se revoca la familia
	OAuthTokenRejected       = "oauth.token.rejected"       // cliente no autenticado, PKCE incorrecto, redirect distinto
	OAuthOrgPolicy           = "oauth.org.policy"
	OAuthOrgAppApproved      = "oauth.org.app_approved"
	OAuthOrgAppRemoved       = "oauth.org.app_removed"
	OAuthOrgAppRequested     = "oauth.org.app_requested" // una persona pidió a un dueño que apruebe la aplicación
	OAuthOrgRequestDismissed = "oauth.org.request_dismissed"
)
