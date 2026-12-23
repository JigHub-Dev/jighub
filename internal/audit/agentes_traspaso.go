package audit

// El cambio de responsable de un agente: pedirlo, anularlo, rechazarlo y aceptarlo.
const (
	AgentTransferRequested = "agent.transfer.requested"
	AgentTransferCancelled = "agent.transfer.cancelled"
	AgentTransferRejected  = "agent.transfer.rejected"
	AgentTransferred       = "agent.transferred"
)
