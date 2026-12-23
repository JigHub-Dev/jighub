package vcuentas

import (
	"jighub/internal/aparatos"
	"strings"
)

// DeviceGroup es lo de una cuenta: la propia o la de un agente a cargo.
type DeviceGroup struct {
	Handle string
	Own    bool
	Items  []aparatos.Item
}

// deviceDetail dice de dónde viene y desde dónde se usó, con lo que haya.
func deviceDetail(x aparatos.Item) string {
	parts := []string{x.Kind.Label()}
	if x.System != "" {
		parts = append(parts, x.System)
	}
	if x.ApprovedBy != "" {
		parts = append(parts, "aprobada por @"+x.ApprovedBy)
	}
	if ips := SessionIPs(x.IP, x.LastIP); ips != "" {
		parts = append(parts, ips)
	}
	return strings.Join(parts, " · ")
}

func deviceItemPath(x aparatos.Item) string {
	return "/ajustes/sesiones/aparatos/" + string(x.Kind) + "/" + x.ID.String() + "/cerrar"
}
