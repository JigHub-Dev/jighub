package audit

// Tokens autorizados con SSO (docs/diseno/tokens-con-sso.md). La anulación y el «hace falta autorizar» los escribe la base
// (migración 20261231730100).
const (
	SSOTokenAuthorized = "sso.token.authorized"
	SSOTokenWithdrawn  = "sso.token.withdrawn"
	SSOTokenAnnulled   = "sso.token.annulled"
	SSOTokenRequired   = "sso.token.required"
	SSOTokenRejected   = "sso.token.rejected" // agrupado, como todo rechazo (agrupado.go)
)
