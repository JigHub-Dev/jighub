package vcuentas

import (
	"context"
	"time"

	"github.com/google/uuid"

	"jighub/internal/oauthsrv"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// DeviceCodeVM es la pantalla donde se escribe el código.
type DeviceCodeVM struct {
	vbase.Page
	Code, Error string
}

// ProjectOption es un proyecto marcable.
type ProjectOption struct {
	ID      uuid.UUID
	Label   string // organización/proyecto
	Checked bool
	NoRole  bool // público y sin rol: una máquina de jig no lo recibe
}

// DeviceApproveVM es la pantalla que aprueba o rechaza una petición.
type DeviceApproveVM struct {
	vbase.Page
	Code        string
	Req         oauthsrv.DeviceRequest
	MyIP        string
	Handle      string
	Agents      []store.User
	Agent       string // id del agente elegido; vacío: en nombre propio
	Land        bool
	All         bool
	Projects    []ProjectOption
	Name        string
	Error       string
	Fingerprint string
	Marked      []string                    // permisos marcados para el programa de terminal
	MarkedAll   bool                        // se pidió «Todo lo que puede hacer un agente»
	First       bool                        // el programa de terminal y una cuenta sin rol en ningún proyecto
	Shortcut    string                      // el atajo que se pulsó (ShortcutPropose, ShortcutFork) o vacío
	Wanted      string                      // el proyecto escrito junto a los atajos
	Unknown     bool                        // lo escrito no es ningún proyecto de la lista
	SSOOrgs     []store.ListSSOGatedOrgsRow // dónde habrá que autorizar la sesión con SSO; un runner, en ninguna
}

// Los atajos de la aprobación del programa de terminal, como viajan en «marcar».
const (
	ShortcutPropose = "proponer"
	ShortcutFork    = "derivar"
)

// DeviceDoneVM es la pantalla de después de decidir.
type DeviceDoneVM struct {
	vbase.Page
	Denied, Runner bool
	Terminal       bool // el programa de terminal
	Name, As       string
	Left           int                         // proyectos que no caben en la sesión
	Empty          bool                        // se aprobó «Todos» y todavía no hay ningún proyecto
	ReadOnly       bool                        // se aprobó sin «Entrar cambios al tronco»
	SSOOrgs        []store.ListSSOGatedOrgsRow // organizaciones donde falta autorizarla con SSO
}

// MachineRow es una sesión de `jig login` o del programa de terminal.
type MachineRow struct {
	ID                uuid.UUID
	Terminal          bool
	Name, OS          string
	As, ApprovedBy    string
	Permissions       string
	Reach             string
	Created, LastUsed time.Time
	LastIP            string
	Expired           bool // dejó de usarse: ya no puede actuar
}

// RunnerRow es un runner en la lista.
type RunnerRow struct {
	ID              uuid.UUID
	Name, Org       string
	Owner           string
	Projects        string
	Waiting         string // de qué proyectos asignados no recibe trabajo todavía
	Revoked         bool   // revocado en el servidor de jig: se enseña, sin nada que hacer con él
	Created, LastOn time.Time
}

// MachinesVM es la lista.
type MachinesVM struct {
	vbase.Page
	Sessions []MachineRow
	Runners  []RunnerRow
	Others   []RunnerRow // de otras personas, en organizaciones que la persona dirige
}

// RunnerProjectRow es un proyecto de un runner; CanRemove, si quien mira puede quitarlo.
type RunnerProjectRow struct {
	ID        uuid.UUID
	Label     string
	CanRemove bool
	Waiting   string // por qué no recibe su trabajo, si no lo recibe
}

// RunnerVM es el detalle de un runner.
type RunnerVM struct {
	vbase.Page
	Runner      store.Runner
	Org, Owner  string
	Fingerprint string
	Mine        bool
	Projects    []RunnerProjectRow
	Addable     []ProjectOption
}

func RunnerURL(id uuid.UUID) string { return vbase.MachinesPath + "/runners/" + id.String() }

// orDash pone una raya donde la máquina no dijo nada.
func orDash(v string) string {
	if v == "" {
		return "—"
	}
	return v
}

func machineName(ctx context.Context, v string) string {
	if v == "" {
		return textos.CuentasConectarMaquinaSinNombre.T(ctx)
	}
	return v
}
