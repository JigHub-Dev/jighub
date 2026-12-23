package audit

// Acciones de la administración de la instalación y de la exportación de la auditoría.
const (
	Exported             = "audit.exported"
	UserDisabled         = "user.disabled"
	UserEnabled          = "user.enabled"
	UserSuspended        = "user.suspended"
	UserUnsuspended      = "user.unsuspended"
	InstanceAdminGranted = "instance.admin.granted"
	InstanceAdminRevoked = "instance.admin.revoked"
	StorageLimitSet      = "storage.limit.set"
	StorageLimitCleared  = "storage.limit.cleared"
	AgentLimitSet        = "agent.limit.set"
	AgentLimitCleared    = "agent.limit.cleared"
	SignupRulesChanged   = "instance.signup.changed"
	RateLimitsChanged    = "instance.limits.changed"
	HealthAlertsChanged  = "instance.alerts.changed"
	UsageReportRead      = "instance.usage.read"
	SignInNoticeChanged  = "instance.signin_notice.updated"
	InactivePolicySet    = "instance.inactive.policy"
	InactiveDisabled     = "instance.inactive.disabled"
	InstanceCaps         = "instance.caps.updated"
)
