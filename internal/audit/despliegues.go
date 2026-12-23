package audit

// Entornos y despliegues (internal/deployments): se apunta lo que configura un entorno, lo que da o niega un visto bueno y,
// por la API, lo que un token pide o mueve.
const (
	EnvironmentSaved   = "deploy.environment.save"
	EnvironmentRemoved = "deploy.environment.remove"
	DeploymentApproved = "deploy.approve"
	DeploymentRejected = "deploy.reject"

	DeploymentRequested = "deploy.request" // pedir o apuntar uno, y la vuelta atrás
	DeploymentStatus    = "deploy.status"

	DeploymentWaitSkipped = "deploy.skip_wait" // una persona saltó la espera

	EnvironmentLocked   = "deploy.environment.lock"
	EnvironmentUnlocked = "deploy.environment.unlock"
)
