package audit

// Tareas en runners. Llevan el nombre de la tarea o del secreto, nunca un valor.
const (
	TaskSecretSet        = "task.secret.set"
	TaskSecretDeleted    = "task.secret.deleted"
	TaskAccepted         = "task.accepted"
	TaskUnaccepted       = "task.accept.removed"
	TaskRunnerAllowed    = "task.runner.allowed"
	TaskRunnerDisallowed = "task.runner.disallowed"
	TaskSecretsDelivered = "task.secrets.delivered"
	TaskRunRequested     = "task.run.requested"
	TaskRunCanceled      = "task.run.canceled"
	TaskRunDeleted       = "task.run.deleted"
	TaskRetentionSet     = "task.retention.set"
	TaskRunsFreed        = "task.runs.freed"
)
