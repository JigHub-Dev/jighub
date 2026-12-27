package vcuentas

import (
	"context"
	"strings"

	"jighub/internal/aparatos"
	"jighub/internal/auth"
	"jighub/internal/textos"
)

// DeviceGroup es lo de una cuenta: la propia o la de un agente a cargo.
type DeviceGroup struct {
	Handle string
	Own    bool
	// Managed: es de un agente a cargo de quien mira; no, una sesión que aprobó para quien ya no lo está.
	Managed bool
	Items   []aparatos.Item
}

// deviceDetail dice de dónde viene y desde dónde se usó, con lo que haya.
func deviceDetail(ctx context.Context, x aparatos.Item) string {
	parts := []string{x.Kind.Label(ctx)}
	if x.System != "" {
		parts = append(parts, x.System)
	}
	if x.ApprovedBy != "" {
		parts = append(parts, textos.CuentasConectarAprobadaPor.T(ctx, x.ApprovedBy))
	}
	if ips := SessionIPsIn(ctx, x.IP, x.LastIP); ips != "" {
		parts = append(parts, ips)
	}
	return strings.Join(parts, " · ")
}

// deviceName es el nombre del aparato; el de una sesión de navegador se arma desde su user agent y se traduce.
func deviceName(ctx context.Context, x aparatos.Item) string {
	if x.Kind == aparatos.Web {
		return auth.DeviceLabelIn(ctx, x.Name)
	}
	return x.Name
}

func deviceItemPath(x aparatos.Item) string {
	return "/ajustes/sesiones/aparatos/" + string(x.Kind) + "/" + x.ID.String() + "/cerrar"
}
