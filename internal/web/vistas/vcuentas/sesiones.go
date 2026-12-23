package vcuentas

import (
	"jighub/internal/auth"
	"jighub/internal/web/vistas/vbase"
	"strconv"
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
}

// ownedText enumera tokens, máquinas, ejecutores y aplicaciones.
func OwnedText(o auth.Owned) string {
	return vbase.Plural(int(o.Tokens), "token", "tokens") + ", " +
		vbase.Plural(int(o.Machines), "máquina conectada", "máquinas conectadas") + ", " +
		vbase.Plural(int(o.Runners), "ejecutor", "ejecutores") + " y " +
		vbase.Plural(int(o.Apps), "aplicación autorizada", "aplicaciones autorizadas")
}

func newDevicesText(n int) string {
	if n == 1 {
		return "Se entró a tu cuenta desde un dispositivo que no conocíamos. Si no fuiste tú, ciérralo y cambia tus formas de entrar en Seguridad."
	}
	return strconv.Itoa(n) + " accesos desde dispositivos que no conocíamos. Si alguno no fue tuyo, ciérralo y cambia tus formas de entrar en Seguridad."
}

// sessionIPs dice desde qué direcciones se usó una sesión, con lo que haya: la de entrada, la última o ninguna.
func SessionIPs(first, last string) string {
	switch {
	case first == "" && last == "":
		return ""
	case first == "":
		return "Último uso desde la IP " + last
	case last == "" || last == first:
		return "IP " + first
	}
	return "Entró desde la IP " + first + " · último uso desde " + last
}
