package textos

import "jighub/internal/idioma"

// Cuánto se lleva de un tope, en la página donde se gasta, y quién topó con el de la API.
var (
	TopesUsoProyectos    = idioma.Nuevo2[int64, int64]("Projects in the last 24 hours: %d of %d (imports, forks and your agents’ projects count).", "Proyectos en las últimas 24 horas: %d de %d (cuentan importar, derivar y los de tus agentes).")
	TopesUsoAgentes      = idioma.Nuevo2[int64, int64]("Agents created in the last 24 hours: %d of %d.", "Altas de agentes en las últimas 24 horas: %d de %d.")
	TopesUsoInvitaciones = idioma.Nuevo2[int64, int64]("Invitations you sent in the last 24 hours: %d of %d.", "Invitaciones que mandaste en las últimas 24 horas: %d de %d.")
	TopesUsoSinContestar = idioma.Nuevo2[int64, int64]("Unanswered in this organization: %d of %d.", "Sin contestar en esta organización: %d de %d.")
	TopesUsoWebhooks     = idioma.Nuevo2[int, int]("%d of %d webhooks in use.", "%d de %d webhooks en uso.")
	TopesVuelveEn        = idioma.Nuevo1[string]("There is room again in %s.", "Vuelve a haber sitio dentro de %s.")
	TopesLoSube          = t("This instance’s administrators can raise that limit.", "Ese tope lo puede subir la administración de esta instalación.")

	// La página de quien pasó el cupo por minuto leyendo: no había enviado nada.
	CodigoAnalisisLlegasteLeyendo = idioma.Nuevo3[string, int, string]("You reached the request limit %s (%d per minute). Wait %s and reload the page.", "Llegaste al máximo de peticiones %s (el máximo es %d por minuto). Espera %s y recarga la página.")

	TopesTitulo = t("Refused for too many requests", "Rechazadas por demasiadas peticiones")
	TopesQue    = idioma.Nuevo1[int]("Accounts that got a 429 from the API or MCP in the last %d days, per-minute and per-day limits alike. The web pages don’t count here. Per-minute limits are changed with “jighub admin limites”.", "Cuentas a las que la API o MCP contestó 429 en los últimos %d días, por topes por minuto o por día. Las páginas de la web no se cuentan aquí. Los topes por minuto se cambian con «jighub admin limites».")
	TopesVeces  = idioma.Nuevo2[int64, string]("%d refused requests, the last on %s", "%d peticiones rechazadas, la última el %s")
)
