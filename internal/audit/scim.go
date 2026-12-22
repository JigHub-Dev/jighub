package audit

// Acciones del aprovisionamiento SCIM. Los nombres son estables. Las que hace el proveedor de identidad llevan como
// actor_kind «scim» y como token_id el del token SCIM; no tienen actor de cuenta.
const (
	ScimTokenCreated   = "scim.token.created"
	ScimTokenRevoked   = "scim.token.revoked"
	ScimTokenRejected  = "scim.token.rejected"
	ScimUserCreate     = "scim.user.create"
	ScimUserUpdate     = "scim.user.update"
	ScimUserDeactivate = "scim.user.deactivate"
	ScimGroupCreate    = "scim.group.create"
	ScimGroupUpdate    = "scim.group.update"
	ScimGroupDelete    = "scim.group.delete"
	ScimGroupReject    = "scim.group.member_rejected"
)

// ActorScim es el actor_kind de lo que hace un token SCIM.
const ActorScim = "scim"
