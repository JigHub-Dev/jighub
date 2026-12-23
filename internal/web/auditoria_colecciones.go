package web

import "jighub/internal/audit"

func init() {
	auditLabels[audit.CollectionCreated] = "Creó una colección"
	auditLabels[audit.CollectionUpdated] = "Cambió una colección"
	auditLabels[audit.CollectionDeleted] = "Borró una colección"
}
