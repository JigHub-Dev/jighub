package audit

// Entornos y despliegues (internal/deployments): se apunta lo que configura un entorno y lo que da o niega un visto bueno.
const (
	EnvironmentSaved   = "deploy.environment.save"
	EnvironmentRemoved = "deploy.environment.remove"
	DeploymentApproved = "deploy.approve"
	DeploymentRejected = "deploy.reject"
)
