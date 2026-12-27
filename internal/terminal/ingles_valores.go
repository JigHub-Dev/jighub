package terminal

import "jighub/internal/enclaro"

// Valores que el servidor manda en español (estados, urgencia y clase de un aviso): al que lee en inglés se le enseñan en
// inglés. Como valores de una opción se siguen escribiendo igual.
var (
	valoresEnIngles = map[string]string{
		"sin-revisar": "unreviewed", "revisado": "reviewed", "con-reparos": "with concerns", "reparos-resueltos": "concerns resolved",
		"activa": "active", "nueva": "new", "vista": "seen", "hecha": "done", "inmediata": "immediate", "resumen": "summary",
	}
	clasesDeAvisoEnIngles = map[string]string{
		"primera-contribucion": "first contribution", "reporte-seguridad": "security report", "seguridad": "security",
		"version-nueva": "new release", "marcador-movido": "bookmark moved", "ruta-cambiada": "path changed", "busqueda-nueva": "new search match",
		"solicitud-app": "application request", "clave": "leaked key", "afecta-fuera": "affects others", "mencion": "mention",
		"aprobacion": "approval", "decision": "decision", "incidente": "incident", "incidente-cerrado": "incident closed",
		"reversion": "revert", "reparacion": "repair", "reparo": "concern", "propuesta": "proposal", "parado": "stopped", "atascado": "stuck",
		"enjambre-atascado": "swarm stuck", "enjambre-destrabado": "swarm moving again", "reporte": "report", "apelacion": "appeal",
		"sancion": "sanction", "apelacion-resuelta": "appeal resolved", "retirada": "takedown", "retirada-resuelta": "takedown resolved",
		"reporte-revisado": "report reviewed", "bloqueo-org": "organization block", "issue-abierto": "issue opened", "dependencia": "dependency",
		"despliegue": "deployment", "tarea-espera": "task waiting", "tarea-fallo": "task failed", "acceso": "access", "historia": "history",
		"espacio": "space", "digest-seguidos": "followed digest", "resumen-dia": "daily summary", "filtro": "filter", "vence": "expiring",
		"pregunta": "question", "cola-agentes": "agent queue", "apartada": "set aside", "tope-agente": "agent limit",
		"agente-atascado": "agent stuck", "presupuesto": "budget", "repeticion": "repetition", "regla": "rule", "caducidad": "expiry",
		"visibilidad": "visibility", "resumen-tarea": "task summary", "analisis-grave": "serious finding", "regla-saltada": "rule skipped",
		"pase": "pass", "reconocimiento": "credit",
	}
)

// claseDeAviso es la clase de un aviso en el idioma de quien llama.
func (p *peticion) claseDeAviso(clase string) string {
	if p.ingles {
		if en, ok := clasesDeAvisoEnIngles[clase]; ok {
			return en
		}
	}
	return enclaro.Aviso(clase)
}
