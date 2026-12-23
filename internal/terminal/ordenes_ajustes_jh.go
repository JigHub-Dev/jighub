package terminal

import "slices"

// Las órdenes de organizaciones, cuentas, ajustes, webhooks, integraciones y seguir, por temas: cada uno en su archivo.
func ordenesAjustesJh() []orden {
	return slices.Concat(ordenesOrganizaciones(), ordenesWebhooksAjustes(), ordenesProyectoAjustes(), ordenesSuscripciones(), ordenesAgenteCuenta(), ordenesIntegraciones(), ordenesProyectoMas(), ordenesClaves(), ordenesPaquetes(), ordenesReportes(), ordenesTrafico())
}
