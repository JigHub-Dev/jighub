package textos

import (
	"context"

	"jighub/internal/idioma"
)

var _ = idioma.Nuevo

var (
	ComunidadPortalFacturacionAuditPlan          = t("Changed plan", "Cambió de plan")
	ComunidadPortalFacturacionAuditCancelada     = t("Canceled the subscription", "Canceló la suscripción")
	ComunidadPortalFacturacionAuditMantenida     = t("Kept the subscription", "Mantuvo la suscripción")
	ComunidadPortalFacturacionAuditMetodo        = t("Chose the test payment method", "Eligió el método de pago de prueba")
	ComunidadPortalFacturacionAuditFactura       = t("A test invoice was issued", "Se emitió una factura de prueba")
	ComunidadPortalFacturacionAuditPeriodo       = t("A subscription period was closed", "Se cerró un periodo de la suscripción")
	ComunidadPortalFacturacionAuditLimite        = t("Set a limit by hand", "Fijó un límite a mano")
	ComunidadPortalFacturacionAuditLimiteQuitado = t("Removed a limit set by hand", "Quitó un límite fijado a mano")
	ComunidadPortalFacturacionAuditCuota         = t("Plan quota used up", "Cuota del plan agotada")
	ComunidadPortalFacturacionLoVen              = t("Maintainers and owners can see the plan", "El plan lo ven los mantenedores y dueños")
	ComunidadPortalFacturacionPideRol            = t("Ask an organization owner to give you the maintainer role.", "Pide a un dueño de la organización que te dé el rol de mantenedor.")
	ComunidadPortalFacturacionNoPlan             = t("We couldn’t read the plan", "No pudimos leer el plan")
	ComunidadPortalFacturacionTitulo             = t("Plan and billing", "Plan y facturación")
	ComunidadPortalFacturacionPrueba             = idioma.Nuevo3[string, int, string]("Your free trial of the %s plan has started (%d days). %s", "Empezó la prueba gratis del plan %s (%d días). %s")
	ComunidadPortalFacturacionCambiado           = idioma.Nuevo3[string, string, string]("You’re now on the %s plan. Invoice %s issued. %s", "Ahora estás en el plan %s. Factura %s emitida. %s")
	ComunidadPortalFacturacionCancelada          = t("Subscription canceled: the plan stays until the end of the period and then you move to Free.", "Suscripción cancelada: el plan sigue hasta el final del periodo y después pasas a Gratis.")
	ComunidadPortalFacturacionSigue              = t("The subscription continues: it will renew at the end of the period.", "La suscripción sigue: se renovará al final del periodo.")
	ComunidadPortalFacturacionMetodoGuardado     = t("Test payment method saved.", "Método de pago de prueba guardado.")
	ComunidadPortalFacturacionNoFactura          = t("We couldn’t read the invoice", "No pudimos leer la factura")
	ComunidadPortalFacturacionFacturaTitulo      = idioma.Nuevo2[string, string]("Invoice %s · %s", "Factura %s · %s")
	ComunidadPortalFacturacionEnPlan             = idioma.Nuevo2[string, string]("%s is now on the %s plan.", "%s está ahora en el plan %s.")
	ComunidadPortalFacturacionNoLimites          = t("We couldn’t read the limits", "No pudimos leer los límites")
	ComunidadPortalFacturacionLimitesMano        = t("Manual limits", "Límites a mano")
	ComunidadPortalFacturacionNumero             = t("Enter a whole number from 0 up, or check “Unlimited”.", "Escribe un número entero de 0 en adelante, o marca «Ilimitado».")
	ComunidadPortalFacturacionFijado             = t("Limit set by hand.", "Límite fijado a mano.")
	ComunidadPortalFacturacionVuelve             = t("The plan limit applies again.", "Volvió a valer el límite del plan.")
)

// Los planes de fábrica están en español en la tabla plans: aquí van sus nombres en los dos idiomas.
var planesDeFabrica = map[string]idioma.Texto{
	"gratis":      t("Free", "Gratis"),
	"equipo":      t("Team", "Equipo"),
	"empresa":     t("Enterprise", "Empresa"),
	"autoalojado": t("Self-hosted", "Autoalojado"),
}

// PlanNombre es el nombre del plan en el idioma de ctx; un nombre cambiado a mano se deja como está.
func PlanNombre(ctx context.Context, key, name string) string {
	if n, ok := planesDeFabrica[key]; ok && n.En(idioma.ES) == name {
		return n.T(ctx)
	}
	return name
}
