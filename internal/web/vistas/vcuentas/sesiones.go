package vcuentas

import (
	"context"
	"strings"

	"jighub/internal/aparatos"
	"jighub/internal/auth"
	"jighub/internal/idioma"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"time"
)

// SessionRow es una sesión activa en la pantalla.
type SessionRow struct {
	ID       string
	Device   string
	IP       string
	LastIP   string
	Created  time.Time
	LastSeen time.Time
	Current  bool
	New      bool
}

// SessionsVM es la pantalla Ajustes → Sesiones.
type SessionsVM struct {
	vbase.Page
	Sessions []SessionRow
	Others   int // sesiones que no son la de esta petición
	NewCount int // accesos desde dispositivos nuevos que todavía no habías visto
	Owned    auth.Owned
	Devices  []DeviceGroup // máquinas, aplicaciones y tokens (aparatos.go)
	// Passkeys son las que se pueden quitar al cortar; vacío si es la única forma de entrar o no hay ninguna.
	Passkeys    []PasskeyRow
	OnlyPasskey bool            // se entra solo con una passkey: no se puede quitar sin añadir otra antes
	Closed      []aparatos.Item // tokens y autorizaciones cerrados hace poco
}

// orgAgents nombra los agentes de organización que tienen algo abierto.
func orgAgents(groups []DeviceGroup) string {
	var names []string
	for _, g := range groups {
		if !g.Own && len(g.Items) > 0 && g.Items[0].OfOrg {
			names = append(names, "@"+g.Handle)
		}
	}
	return strings.Join(names, ", ")
}

// cuentasEntrarEnEspanol sirve a SessionIPs, que usan las pantallas que todavía no pasan el idioma de la petición.
var cuentasEntrarEnEspanol = idioma.Con(context.Background(), string(idioma.ES))

// OwnedText enumera tokens, máquinas, ejecutores y aplicaciones.
func OwnedText(ctx context.Context, o auth.Owned) string {
	return textos.CuentasEntrarCuantosTokens.T(ctx, int(o.Tokens)) + ", " +
		textos.CuentasEntrarCuantasMaquinas.T(ctx, int(o.Machines)) + ", " +
		textos.CuentasEntrarCuantosEjecutor.T(ctx, int(o.Runners)) + " " + textos.CuentasEntrarY.T(ctx) + " " +
		textos.CuentasEntrarCuantasApps.T(ctx, int(o.Apps))
}

func newDevicesText(ctx context.Context, n int) string {
	return textos.CuentasEntrarDispositivos.T(ctx, n)
}

// SessionIPs es SessionIPsIn en español.
func SessionIPs(first, last string) string { return SessionIPsIn(cuentasEntrarEnEspanol, first, last) }

// SessionIPsIn dice desde qué direcciones se usó una sesión, con lo que haya: la de entrada, la última o ninguna.
func SessionIPsIn(ctx context.Context, first, last string) string {
	switch {
	case first == "" && last == "":
		return ""
	case first == "":
		return textos.CuentasEntrarUltimoUsoIP.T(ctx, last)
	case last == "" || last == first:
		return textos.CuentasEntrarIP.T(ctx, first)
	}
	return textos.CuentasEntrarIPs.T(ctx, first, last)
}
