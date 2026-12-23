package audit

// Parar y reanudar (internal/accounts/parada.go). Distinto de la pausa (agent.paused), que no deja ni leer.
const (
	AgentHalted   = "agent.halted"
	AgentUnhalted = "agent.unhalted"
	SwarmHalted   = "project.swarm_halted"
	SwarmResumed  = "project.swarm_resumed"
	// AgentContained resume una contención (internal/web/contener.go): lo que se hizo y lo que no.
	AgentContained = "agent.contained"
)
