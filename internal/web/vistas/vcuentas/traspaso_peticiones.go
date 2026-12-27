package vcuentas

import (
	"context"

	"github.com/google/uuid"
	"jighub/internal/accounts"
	"jighub/internal/idioma"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// IncomingTransferVM es la pantalla de una petición para quien la contesta.
type IncomingTransferVM struct {
	vbase.Page
	T accounts.IncomingTransfer
}

// Keeps dice cuántas personas conservan acceso, y si quien lo pide es una. No nombra a las demás.
func (vm IncomingTransferVM) Keeps(ctx context.Context) string {
	n, role := vm.T.Kept, vm.T.RequesterRole
	switch {
	case n == 0:
		return textos.CuentasEmpresaPeticionNadieConserva.T(ctx)
	case n == 1 && role != "":
		return textos.CuentasEmpresaPeticionQuienPide.T(ctx, vm.T.RequestedBy, roleName(ctx, role))
	case n == 1:
		return textos.CuentasEmpresaPeticionUnaConserva.T(ctx)
	}
	out := textos.CuentasEmpresaPeticionConservan.T(ctx, n)
	if role != "" {
		out += " " + textos.CuentasEmpresaPeticionUnaEs.T(ctx, vm.T.RequestedBy, roleName(ctx, role))
	}
	return out
}

// Losses son las líneas de lo que se borra o deja de tener acceso: cuántos, sin nombres.
func (vm IncomingTransferVM) Losses(ctx context.Context) []string {
	out := []string{textos.CuentasEmpresaPeticionAccesoOrg.T(ctx, vm.T.Origin)}
	count := func(k int, many idioma.Plural) {
		if k > 0 {
			out = append(out, many.T(ctx, k))
		}
	}
	n := vm.T.Losses
	count(vm.T.Teams, textos.CuentasEmpresaPeticionEquipos)
	switch {
	case n.Agents == 1:
		out = append(out, textos.CuentasEmpresaTraspasoUnAgente.T(ctx, vm.T.Origin))
	case n.Agents > 1:
		out = append(out, textos.CuentasEmpresaPeticionAgentes.T(ctx, int(n.Agents), vm.T.Origin))
	}
	count(vm.T.Secrets, textos.CuentasEmpresaPeticionSecretos)
	count(int(n.Runners), textos.CuentasEmpresaPeticionRunners)
	count(int(n.CiPolicies), textos.CuentasEmpresaTraspasoPoliticasCI)
	count(int(n.Webhooks), textos.CuentasEmpresaTraspasoWebhooks)
	count(int(n.Mirrors), textos.CuentasEmpresaPeticionEnvios)
	count(int(n.DeployKeys), textos.CuentasEmpresaPeticionLlaves)
	count(int(n.Automations), textos.CuentasEmpresaTraspasoAutomatas)
	count(int(n.Sites), textos.CuentasEmpresaPeticionSitios)
	return out
}

func TransferRequestURL(dest string, id uuid.UUID) string {
	return "/orgs/" + dest + "/peticiones-de-traspaso/" + id.String()
}
