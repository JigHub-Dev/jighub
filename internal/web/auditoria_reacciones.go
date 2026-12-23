package web

import "jighub/internal/audit"

func init() {
	auditLabels[audit.ReactionAdded] = "Puso una reacción"
	auditLabels[audit.ReactionRemoved] = "Quitó una reacción"
}
