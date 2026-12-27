package textos

// Lo que se dice cuando algo no se pudo leer, para no enseñarlo como si no hubiera nada.
var (
	ErrARecarga = t("Reload the page in a moment.", "Recarga la página en un momento.")

	ErrAColeccionesSinLeer = t("The collections could not be read. Reload the page in a moment.", "No se pudieron leer las colecciones. Recarga la página en un momento.")
	ErrAColeccionSinLeer   = t("The projects of this collection could not be read. Reload the page in a moment.", "No se pudieron leer los proyectos de esta colección. Recarga la página en un momento.")
	ErrAColeccionNoEditar  = t("We could not read the collection's projects", "No pudimos leer los proyectos de la colección")

	ErrASilenciadosSinLeer = t("We could not read which agents you have muted. Reload the page in a moment.", "No pudimos leer qué agentes tienes silenciados. Recarga la página en un momento.")

	ErrAAnalisisSinLeer    = t("The analysis reports could not be read, so there may be findings that are not shown. Reload the page in a moment.", "No se pudieron leer los informes de análisis: puede haber resultados que no se ven. Recarga la página en un momento.")
	ErrAAnalisisCambiadas  = t("The coverage of the added lines could not be read.", "No se pudo leer la cobertura de las líneas añadidas.")
	ErrAAnalisisPruebas    = t("The unstable and slow tests could not be read. Reload the page in a moment.", "No se pudieron leer las pruebas inestables y lentas. Recarga la página en un momento.")
	ErrAAnalisisSiAvisamos = t("We could not read whether you asked for notifications. Reload the page before changing it.", "No pudimos leer si pediste avisos. Recarga la página antes de cambiarlo.")
	ErrAComprobacionesLeer = t("The external checks could not be read. Reload the page before deciding on them.", "No se pudieron leer las comprobaciones externas. Recarga la página antes de decidir con ellas.")
	ErrAEnlaceSinMirar     = t("jig did not answer, so we don't know what project has this name today. Reload the page in a moment.", "jig no contestó: no sabemos qué proyecto tiene hoy ese nombre. Recarga la página en un momento.")
	ErrACorridasSinLeer    = t("jig's test runs could not be read. Reload the page in a moment.", "No se pudieron leer las corridas de jig. Recarga la página en un momento.")
	ErrAAgenteHoySinLeer   = t("Today's activity and brakes could not be read. Reload the page in a moment.", "No se pudo leer su actividad ni sus frenos de hoy. Recarga la página en un momento.")
	ErrATraspasosSinLeer   = t("We could not read whether someone asked you to take over an agent. Reload the page in a moment.", "No pudimos leer si alguien te pide responder por un agente. Recarga la página en un momento.")
	ErrAArchivosSinLeer    = t("The repository files could not be read, so we don't know which ones are missing. Reload the page in a moment.", "No se pudieron leer los archivos del repositorio: no sabemos cuáles faltan. Recarga la página en un momento.")
	ErrAArchivoNoLeido     = t("We could not read the project's files", "No pudimos leer los archivos del proyecto")
	ErrASinLeer            = t("Not read", "Sin leer")
	ErrAGenteSinLeer       = t("This list could not be read. Reload the page in a moment.", "No se pudo leer esta lista. Recarga la página en un momento.")
	ErrAModeracionSinLeer  = t("Moderation (reports not read)", "Moderación (reportes sin leer)")
	ErrAContribIssues      = t("The issues to start with could not be read. Reload the page in a moment.", "No se pudieron leer los issues para empezar. Recarga la página en un momento.")
	ErrAContribPropuestas  = t("The open proposals could not be read. Reload the page in a moment.", "No se pudieron leer las propuestas abiertas. Recarga la página en un momento.")
)
