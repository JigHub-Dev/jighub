package textos

import "jighub/internal/idioma"

var _ = idioma.Nuevo

var (
	ComunidadPortalSitioRompio       = t("Something broke", "Algo se rompió")
	ComunidadPortalSitioReintenta    = t("Try again in a few seconds.", "Vuelve a probar en unos segundos.")
	ComunidadPortalSitioMetodo       = t("Method not allowed", "Método no admitido")
	ComunidadPortalSitioSoloLee      = t("A site is read-only.", "Un sitio solo se lee.")
	ComunidadPortalSitioNoAdmitido   = t("Not allowed", "No admitido")
	ComunidadPortalSitioSinWorkers   = t("jighub sites don’t register service workers.", "Los sitios de jighub no registran service workers.")
	ComunidadPortalSitioNoSeAbrio    = t("Couldn’t open it", "No se pudo abrir")
	ComunidadPortalSitioPaseCaducado = t("The pass expired or isn’t valid here. Open the site’s address again.", "El pase caducó o no vale aquí. Vuelve a abrir la dirección del sitio.")
	ComunidadPortalSitioSinPublicar  = t("Nothing has been published yet", "Todavía no hay nada publicado")
	ComunidadPortalSitioSinCambio    = t("The project doesn’t have a change yet that this site can show.", "El proyecto no tiene aún un cambio que este sitio pueda enseñar.")
	ComunidadPortalSitioGrande       = t("File too large", "Archivo demasiado grande")
	ComunidadPortalSitioHasta25      = t("A site serves files of up to 25 MiB.", "Un sitio sirve archivos de hasta 25 MiB.")
	ComunidadPortalSitioNada         = t("There’s nothing here", "No hay nada aquí")
	ComunidadPortalSitioRevisa       = t("Check the address.", "Revisa la dirección.")
	ComunidadPortalSitioTrafico      = t("Too much traffic", "Demasiado tráfico")
	ComunidadPortalSitioTope         = t("The limit for this site or for your address was exceeded. Come back later.", "Se pasó el tope de este sitio o de tu dirección. Vuelve más tarde.")
	ComunidadPortalSitioOcupado      = t("The server is busy", "El servidor está ocupado")
	ComunidadPortalSitioNoDisponible = t("Not available", "No disponible")
	ComunidadPortalSitioNoSeLeyo     = t("The site couldn’t be read. Try again in a few seconds.", "No se pudo leer el sitio. Vuelve a probar en unos segundos.")
)

// La pestaña de la administración.
var ComunidadPortalSitiosPestana = t("Sites", "Sitios")
