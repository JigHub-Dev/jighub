package vcuentas

import (
	"github.com/google/uuid"
	"jighub/internal/accounts"
	"jighub/internal/web/vistas/vbase"
	"strconv"
)

// IncomingTransferVM es la pantalla de una petición para quien la contesta.
type IncomingTransferVM struct {
	vbase.Page
	T accounts.IncomingTransfer
}

// Keeps dice cuántas personas conservan acceso, y si quien lo pide es una. No nombra a las demás.
func (vm IncomingTransferVM) Keeps() string {
	n, role := vm.T.Kept, vm.T.RequesterRole
	switch {
	case n == 0:
		return "Nadie conserva un acceso dado persona a persona."
	case n == 1 && role != "":
		return "@" + vm.T.RequestedBy + ", que lo pide, conserva su acceso como " + role.Label() + "."
	case n == 1:
		return "Una persona conserva el acceso que tiene dado persona a persona."
	}
	out := strconv.Itoa(n) + " personas conservan el acceso que tienen dado persona a persona."
	if role != "" {
		out += " Una es @" + vm.T.RequestedBy + ", que lo pide, como " + role.Label() + "."
	}
	return out
}

// Losses son las líneas de lo que se borra o deja de tener acceso: cuántos, sin nombres.
func (vm IncomingTransferVM) Losses() []string {
	out := []string{"El acceso de quien lo tenía por ser de " + vm.T.Origin + "."}
	count := func(k int, one, many string) {
		switch {
		case k == 1:
			out = append(out, one)
		case k > 1:
			out = append(out, strconv.Itoa(k)+" "+many)
		}
	}
	n := vm.T.Losses
	count(vm.T.Teams, "El acceso de un equipo.", "accesos de equipos.")
	count(int(n.Agents), "El acceso de un agente de "+vm.T.Origin+".", "accesos de agentes de "+vm.T.Origin+".")
	count(vm.T.Secrets, "Un secreto de tareas.", "secretos de tareas.")
	count(int(n.Runners), "La asignación de un runner.", "asignaciones de runners.")
	count(int(n.CiPolicies), "Una política de identidad de CI.", "políticas de identidad de CI.")
	count(int(n.Webhooks), "Un webhook del proyecto.", "webhooks del proyecto.")
	count(int(n.Mirrors), "Un envío a git y su credencial.", "envíos a git y sus credenciales.")
	count(int(n.DeployKeys), "Una llave SSH del proyecto.", "llaves SSH del proyecto.")
	count(int(n.Automations), "Una automatización.", "automatizaciones.")
	count(int(n.Sites), "El sitio web publicado, que se apaga.", "sitios web publicados, que se apagan.")
	count(int(n.BoardCards), "La tarjeta de un issue en un tablero de "+vm.T.Origin+".", "tarjetas de sus issues en tableros de "+vm.T.Origin+".")
	return out
}

func TransferRequestURL(dest string, id uuid.UUID) string {
	return "/orgs/" + dest + "/peticiones-de-traspaso/" + id.String()
}
