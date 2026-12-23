package audit

// Cola de agentes (docs/diseno/COLA-DE-AGENTES.md). Nunca el texto borrado.
const (
	QueueAttemptErased = "issue.queue.attempt_erased"
	QueueBreakerLifted = "project.queue.breaker_lifted"
	QueueBreakerSet    = "project.queue.breaker"
	QueuePaused        = "project.queue.paused"
	QueueResumed       = "project.queue.resumed"
	QueueSettings      = "project.queue.settings"
)
