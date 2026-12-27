package textos

import "jighub/internal/idioma"

// La tarjeta al compartir un enlace y los metadatos que la acompañan. Las formas de plural van sin cifra: la tarjeta la dibuja
// aparte, en grande.
var (
	TarjetaProyecto     = t("Public project", "Proyecto público")
	TarjetaPersona      = t("Person", "Persona")
	TarjetaAgente       = t("Agent", "Agente")
	TarjetaOrganizacion = t("Organization", "Organización")

	TarjetaAgentes      = idioma.NuevoPlural("agent in the last 24\u00a0h", "agents in the last 24\u00a0h", "agente en las últimas 24\u00a0h", "agentes en las últimas 24\u00a0h")
	TarjetaCambios      = idioma.NuevoPlural("change on the trunk", "changes on the trunk", "cambio en el tronco", "cambios en el tronco")
	TarjetaUltimoCambio = t("last change", "último cambio")
	TarjetaProyectos    = idioma.NuevoPlural("public project", "public projects", "proyecto público", "proyectos públicos")
	TarjetaEstrellas    = idioma.NuevoPlural("star", "stars", "estrella", "estrellas")

	TarjetaVerde      = t("All green", "Todo en verde")
	TarjetaRojo       = t("Tests failing", "Pruebas en rojo")
	TarjetaRojos      = idioma.Nuevo2[int, int]("%d of %d projects failing", "%d de %d proyectos en rojo")
	TarjetaPctVerde   = idioma.Nuevo1[int]("%d%% of changes green", "%d %% de los cambios en verde")
	TarjetaRevertidos = idioma.NuevoPlural("%s reverted", "%s reverted", "%s revertido", "%s revertidos")

	TarjetaAlt             = idioma.Nuevo1[string]("Card for %s", "Tarjeta de %s")
	TarjetaSinDescripcion  = idioma.Nuevo1[string]("Public project by %s on jighub, with its trunk, its history and who wrote each line.", "Proyecto público de %s en jighub, con su tronco, su historia y la autoría de cada línea.")
	TarjetaTituloCodigo    = idioma.Nuevo1[string]("Code · %s", "Código · %s")
	TarjetaCarpeta         = idioma.Nuevo3[string, string, string]("Folder %s of %s at %s.", "Carpeta %s de %s en %s.")
	TarjetaArchivo         = idioma.Nuevo3[string, string, string]("File %s of %s at %s.", "Archivo %s de %s en %s.")
	TarjetaCambioDelTronco = idioma.Nuevo2[string, string]("Change %s on the trunk of %s.", "Cambio %s del tronco de %s.")

	// Ajustes → Presentación: qué sale al compartir.
	TarjetaAlCompartir  = t("When someone shares the link", "Cuando alguien comparte el enlace")
	TarjetaVistaPrevia  = t("Preview of the shared image", "Vista previa de la imagen que se comparte")
	TarjetaOrigenSubida = t("The image you uploaded.", "La imagen que subiste.")
	TarjetaOrigenReadme = t("The cover of your README.", "La portada de tu README.")
	TarjetaOrigenDatos  = t("The project name and figures.", "El nombre del proyecto y sus datos.")
	TarjetaUsarDatos    = t("Use name and figures instead", "Usar nombre y datos")
	TarjetaUsarReadme   = t("Use my README cover", "Usar la portada de mi README")
	TarjetaElegida      = t("Saved. New shares use it.", "Guardado. Se verá al compartir a partir de ahora.")
)
