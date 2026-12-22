package audit

// Acciones de la identidad de CI (políticas de confianza y el intercambio del token OIDC de un trabajo de CI). Los nombres son
// estables: los consumen la API, los webhooks y las búsquedas. Ningún evento lleva el token del CI ni el de jighub.
const (
	CITrustCreated   = "ci.trust.created"
	CITrustUpdated   = "ci.trust.updated"   // se pausó o se reactivó
	CITrustConfirmed = "ci.trust.confirmed" // alguien pasó a responder por ella y empezó otro plazo
	CITrustExpired   = "ci.trust.expired"   // quien respondía por ella dejó de poder
	CITrustDeleted   = "ci.trust.deleted"
	CITrustTested    = "ci.trust.tested"
	CIExchange       = "ci.exchange" // un trabajo de CI cambió su token OIDC por uno de jighub; con resultado denied, se rechazó
)
