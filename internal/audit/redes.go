package audit

// Redes de una organización (docs/diseno/redes-de-organizacion.md).
const (
	OrgNetworksChanged        = "org.networks.changed"
	OrgNetworksRemovedByAdmin = "org.networks.removed_by_admin"
	OrgNetworksRejected       = "org.networks.rejected" // agrupado, como todo rechazo (agrupado.go)
)
