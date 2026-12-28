package textos

import "jighub/internal/idioma"

// Lo que una cuenta deja puesto: al desactivar un agente y al quitar a alguien de un proyecto o de una organización.
var (
	CuentasDejadoAgente = idioma.NuevoPlural("It created %s webhook that is still sending", "It created %s webhooks that are still sending",
		"Creó %s webhook que sigue enviando", "Creó %s webhooks que siguen enviando")
	CuentasDejadoQueda         = idioma.Nuevo1[string]("What %s set up here stays in place. Review it:", "Lo que %s dejó puesto aquí se queda. Revísalo:")
	CuentasDejadoWebhook       = idioma.Nuevo2[string, string]("Webhook “%s” in %s", "Webhook «%s» en %s")
	CuentasDejadoWebhookParado = idioma.Nuevo2[string, string]("Webhook “%s” in %s (stopped)", "Webhook «%s» en %s (parado)")
	CuentasDejadoSecreto       = idioma.Nuevo2[string, string]("Task secret %s in %s", "Secreto de tareas %s en %s")
	CuentasDejadoToken         = idioma.Nuevo2[string, string]("Token “%s” of agent @%s", "Token «%s» del agente @%s")
)
