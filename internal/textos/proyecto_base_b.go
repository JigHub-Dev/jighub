package textos

import (
	"context"
	"fmt"

	"jighub/internal/idioma"
)

// Textos de los paquetes de dominio. Muchos de ellos los siguen devolviendo en español a la API, al terminal y a lo que se
// guarda; la web pide el del idioma de quien mira.

// ProyectoBaseBEnEspanol es el contexto de lo que se escribe en español: la API, los registros y lo que se guarda.
var ProyectoBaseBEnEspanol = idioma.Con(context.Background(), string(idioma.ES))

// hechos
var (
	ProyectoBaseBNacioPrivado   = t("The project started out private", "El proyecto nació privado")
	ProyectoBaseBNacioInterno   = t("The project started out internal", "El proyecto nació interno")
	ProyectoBaseBNacioPublico   = t("The project started out public", "El proyecto nació público")
	ProyectoBaseBPrivado        = t("private", "privado")
	ProyectoBaseBInterno        = t("internal", "interno")
	ProyectoBaseBPublico        = t("public", "público")
	ProyectoBaseBPasoDe         = idioma.Nuevo2[string, string]("The project went from %s to %s", "El proyecto pasó de %s a %s")
	ProyectoBaseBArchivado      = t("The project was archived", "Se archivó el proyecto")
	ProyectoBaseBReabierto      = t("The project was reopened", "Se reabrió el proyecto")
	ProyectoBaseBDireccion      = idioma.Nuevo2[string, string]("The project’s address changed from “%s” to “%s”", "La dirección del proyecto pasó de «%s» a «%s»")
	ProyectoBaseBNacioDerivado  = t("The project started as a fork of another", "El proyecto nació como derivado de otro")
	ProyectoBaseBSitioEncendido = t("The website was turned on", "Se encendió el sitio web")
	ProyectoBaseBSitioApagado   = t("The website was turned off", "Se apagó el sitio web")
	ProyectoBaseBWikiCreada     = t("A wiki page was created", "Se creó una página de la wiki")
	ProyectoBaseBWikiEditada    = t("A wiki page was edited", "Se editó una página de la wiki")
	ProyectoBaseBWikiBorrada    = t("A wiki page was deleted", "Se borró una página de la wiki")
	ProyectoBaseBWikiRecuperada = t("A wiki page was restored", "Se recuperó una página de la wiki")
	ProyectoBaseBNotaIncidente  = t("A note was added to an incident", "Se anotó algo en un incidente")
	ProyectoBaseBNotaBorrada    = t("An incident note was deleted", "Se borró una nota de un incidente")
)

// imaging
var (
	ProyectoBaseBImagenAnimada     = t("That WebP is animated. Save it as a still image and upload it again.", "Ese WebP es animado. Guárdalo como imagen fija y vuelve a subirlo.")
	ProyectoBaseBImagenPesada      = t("As WebP or GIF the image has too many pixels: 12 megapixels at most, and 8 if it’s a lossless or transparent WebP. Shrink it or save it as JPG.", "Como WebP o GIF la imagen tiene demasiados píxeles: como mucho 12 megapíxeles, y 8 si es un WebP sin pérdida o con transparencia. Redúcela o guárdala como JPG.")
	ProyectoBaseBImagenCostosa     = t("We couldn’t read the image: decoding it takes too much. Shrink it or save it as JPG or PNG.", "No pudimos leer la imagen: cuesta demasiado decodificarla. Redúcela o guárdala como JPG o PNG.")
	ProyectoBaseBImagenOcupado     = t("Other images are being processed. Wait a few seconds and try again.", "Hay otras imágenes en proceso. Espera unos segundos y prueba otra vez.")
	ProyectoBaseBImagenFormato     = t("Use JPG or PNG.", "Usa JPG o PNG.")
	ProyectoBaseBImagenRota        = t("We couldn’t read the image: the file is damaged.", "No pudimos leer la imagen: el archivo está dañado.")
	ProyectoBaseBImagenPixeles     = t("The image has too many pixels. Shrink it and upload it again.", "La imagen tiene demasiados píxeles. Redúcela y vuelve a subirla.")
	ProyectoBaseBImagenProfundidad = t("The image uses 16 bits per channel. Save it with 8 bits and upload it again.", "La imagen usa 16 bits por canal. Guárdala en 8 bits y vuelve a subirla.")
	ProyectoBaseBImagenCMYK        = t("The image is in CMYK (print colors). Save it as RGB and upload it again.", "La imagen está en CMYK (colores de imprenta). Guárdala en RGB y vuelve a subirla.")
	ProyectoBaseBImagenMuestreo    = t("That JPEG uses an uncommon color sampling. Save it again as a standard JPEG and re-upload it.", "Ese JPEG usa un muestreo de color poco común. Vuelve a guardarlo como JPEG normal y súbelo otra vez.")
	ProyectoBaseBImagenPasadas     = t("That progressive JPEG has too many scans. Save it again as a standard JPEG and re-upload it.", "Ese JPEG progresivo tiene demasiadas pasadas. Vuelve a guardarlo como JPEG normal y súbelo otra vez.")
)

// integridad
var (
	ProyectoBaseBIntegProyectos         = t("Project repositories in jig", "Repositorios de los proyectos en jig")
	ProyectoBaseBIntegAdjuntos          = t("Release attachments", "Archivos adjuntos a versiones")
	ProyectoBaseBIntegDescargas         = t("Release code downloads", "Descargas de código de las versiones")
	ProyectoBaseBIntegPaquetes          = t("Package files", "Archivos de paquetes")
	ProyectoBaseBIntegSobraJig          = t("Projects in jig that jighub doesn’t know", "Proyectos en jig que jighub no conoce")
	ProyectoBaseBIntegSobraDisco        = t("Files on disk that the database doesn’t list", "Archivos en disco que la base no nombra")
	ProyectoBaseBIntegRemedioProyectos  = t("restore jigd’s store from the backup (docs/DESPLIEGUE.md, “Respaldos”)", "repón el almacén de jigd desde el respaldo (docs/DESPLIEGUE.md, «Respaldos»)")
	ProyectoBaseBIntegRemedioAdjuntos   = t("restore the data folder from the backup, or upload the file to its release again", "repón la carpeta de datos desde el respaldo, o vuelve a subir el archivo a su versión")
	ProyectoBaseBIntegRemedioDescargas  = t("nothing is lost: prepare the downloads again in the release", "no se pierde nada: en la versión, vuelve a preparar las descargas")
	ProyectoBaseBIntegRemedioPaquetes   = t("restore the data folder from the backup, or publish another version of the package", "repón la carpeta de datos desde el respaldo, o publica otra versión del paquete")
	ProyectoBaseBIntegRemedioSobraJig   = t("nothing is deleted on its own: if they belong to another use of the same jigd, leave them; if they are leftovers, remove them on the server", "no se borra nada solo: si son de otro uso del mismo jigd, déjalos; si son restos, quítalos en el servidor")
	ProyectoBaseBIntegRemedioSobraDisco = t("nothing is deleted on its own: check they aren’t something else before removing them from the data folder", "no se borra nada solo: comprueba que no sean de otra cosa antes de quitarlos de la carpeta de datos")
	ProyectoBaseBIntegSinTiempo         = t("there wasn’t time to check everything: repeat it on the server with “jighub admin integridad”", "no dio tiempo a revisarlo todo: repítelo en el servidor con «jighub admin integridad»")
	ProyectoBaseBIntegSinProyectos      = t("the projects couldn’t be read", "no se pudieron leer los proyectos")
	ProyectoBaseBIntegSinJigd           = t("jigd isn’t answering", "jigd no contesta")
	ProyectoBaseBIntegSinLista          = t("the list couldn’t be read", "no se pudo leer la lista")
	ProyectoBaseBIntegSinCarpeta        = t("the data folder couldn’t be walked", "no se pudo recorrer la carpeta de datos")
	ProyectoBaseBIntegEnRegistro        = t("; the reason is in the log", "; el motivo está en el registro")
	ProyectoBaseBIntegFalta             = t("missing", "falta")
	ProyectoBaseBIntegTamano            = t("different size", "tamaño distinto")
	ProyectoBaseBIntegSuma              = t("different content", "contenido distinto")
	ProyectoBaseBIntegSinComprobar      = t("couldn’t be checked", "no se pudo comprobar")
	ProyectoBaseBIntegDesligado         = t("unlinked from jig", "desligado de jig")
	ProyectoBaseBIntegEnDuda            = t("in doubt: jig has another one with its name", "en duda: jig tiene otro con su nombre")
	ProyectoBaseBIntegSobra             = t("extra", "sobra")
	ProyectoBaseBIntegCuentas           = idioma.Nuevo3[string, int, int]("%s: %d checked, %d good", "%s: %d revisados, %d bien")
	ProyectoBaseBIntegMalas             = idioma.Nuevo2[int, int](", %d bad, %d warnings", ", %d mal, %d avisos")
	ProyectoBaseBIntegSinRevisar        = idioma.Nuevo1[string]("NOT CHECKED: %s", "SIN REVISAR: %s")
	ProyectoBaseBIntegNombreEnServidor  = t("(the name is shown on the server)", "(el nombre sale en el servidor)")
	ProyectoBaseBIntegMas               = idioma.Nuevo1[int]("and %d more", "y %d más")
	ProyectoBaseBIntegHayDanos          = t("Some things are missing or damaged.", "Faltan cosas o están dañadas.")
	ProyectoBaseBIntegIncompleto        = t("Nothing lost in what was checked, but not everything was checked.", "Nada perdido en lo revisado, pero no se revisó todo.")
	ProyectoBaseBIntegTodoEsta          = t("Everything the database lists is there.", "Todo lo que dice la base está.")
	ProyectoBaseBIntegSinSumas          = t("Files were checked for presence and size, not content (“jighub admin integridad --sumas”).", "Se comparó que los archivos estén y su tamaño, no su contenido («jighub admin integridad --sumas»).")
)

// jobs (se guardan y se enseñan después)
var (
	ProyectoBaseBCargaFallo     = t("The file couldn’t be imported and nothing landed. Upload it again; if it keeps happening, tell whoever administers the installation.", "No se pudo importar el archivo y no entró nada. Súbelo otra vez; si se repite, avisa a quien administra la instalación.")
	ProyectoBaseBCopiaSinMotivo = t("jig couldn’t open the source project to copy it and didn’t say why. Nothing was created; try later.", "jig no pudo abrir el proyecto de origen para copiarlo y no dijo por qué. No se creó nada; prueba más tarde.")
	ProyectoBaseBCopiaOcupado   = t("The server stayed busy with other copies. Nothing was created; ask again later.", "El servidor siguió ocupado con otras copias. No se creó nada; vuelve a pedirla más tarde.")
	ProyectoBaseBTrabajoFallo   = t("The job failed and couldn’t be closed. Resume it.", "El trabajo falló y no pudo cerrarse. Reanúdala.")
	ProyectoBaseBSinEntrega     = t("the delivery couldn’t be attempted", "no se pudo intentar la entrega")
)

// licencia
var (
	ProyectoBaseBLicenciaMIT  = t("MIT License", "Licencia MIT")
	ProyectoBaseBLicenciaBSD3 = t("3-Clause BSD", "BSD de 3 cláusulas")
	ProyectoBaseBLicenciaBSD2 = t("2-Clause BSD", "BSD de 2 cláusulas")
	ProyectoBaseBLicenciaISC  = t("ISC License", "Licencia ISC")
	ProyectoBaseBLicenciaBSD0 = t("Zero-Clause BSD", "BSD de cero cláusulas")
)

// llevar: un cambio a otro tronco
var (
	ProyectoBaseBLlevarSinMotivo     = t("Write why it’s being backported: it stays in the trunk’s history.", "Escribe por qué se lleva: queda en la historia del tronco.")
	ProyectoBaseBLlevarUnaLinea      = t("The reason goes on a single line.", "El motivo va en una sola línea.")
	ProyectoBaseBLlevarMotivoLargo   = idioma.Nuevo1[int]("The reason allows %d characters.", "El motivo admite %d caracteres.")
	ProyectoBaseBLlevarPrimerCambio  = t("A project’s first change can’t be backported to another trunk.", "El primer cambio de un proyecto no se puede llevar a otro tronco.")
	ProyectoBaseBLlevarLlegoDesde    = idioma.Nuevo2[any, any]("@%v reached principal from %v. There’s nothing to backport.", "@%v llegó a principal desde %v. No hay nada que llevar.")
	ProyectoBaseBLlevarNacio         = idioma.Nuevo3[string, string, any]("%v was born from %v, which already includes @%v. There’s nothing to backport.", "%v nació de %v, que ya incluye @%v. No hay nada que llevar.")
	ProyectoBaseBLlevarChocaTronco   = idioma.Nuevo2[any, any]("@%v clashes with trunk %v. Nothing landed.", "@%v choca con el tronco %v. No entró nada.")
	ProyectoBaseBLlevarDeshecho      = idioma.Nuevo3[any, any, any]("It landed in %v as @%v and was undone there. If you want it again, ask for it: `again` in the API, --otra-vez in “cambio llevar”, or from a machine with jig: jig graft principal@%v \"why\" --again.", "En %v entró como @%v y allí se deshizo. Si lo quieres de nuevo, pídelo: `again` en la API, --otra-vez en «cambio llevar», o desde una máquina con jig: jig graft principal@%v \"por qué\" --again.")
	ProyectoBaseBLlevarSinTronco     = idioma.Nuevo1[string]("There’s no open trunk named %q to backport changes to. GET …/changes/{tx}/graft (in jh, “cambio llevar” without --a) says where it can go.", "No hay un tronco abierto llamado %q al que llevar cambios. GET …/changes/{tx}/graft (en jh, «cambio llevar» sin --a) dice a cuáles puede ir.")
	ProyectoBaseBLlevarYaTiene       = idioma.Nuevo2[any, any]("Trunk %v already has what @%v does. There’s nothing to backport.", "El tronco %v ya tiene lo que hace @%v. No hay nada que llevar.")
	ProyectoBaseBLlevarMismasLineas  = t("the target has something else on the same lines and jig can’t combine them", "el destino tiene otra cosa en las mismas líneas y jig no puede combinarlo")
	ProyectoBaseBLlevarNoExisteAlli  = t("it doesn’t exist in the target (it was deleted, moved or never there)", "en el destino no existe (se borró, se movió o nunca estuvo)")
	ProyectoBaseBLlevarLoBorra       = t("this change deletes it and the target has it different", "este cambio lo borra y el destino lo tiene distinto")
	ProyectoBaseBLlevarLoCrea        = t("this change creates it and the target already has another one at that path", "este cambio lo crea y el destino ya tiene otro en esa ruta")
	ProyectoBaseBLlevarRevertido     = idioma.Nuevo1[string]("jig didn’t land the change: it brings back content that was reverted and can’t test it without a work folder. From a machine with jig: jig start on that trunk and jig graft there. %s", "jig no entró el cambio: vuelve a poner contenido que se revirtió y sin una carpeta de trabajo no lo puede probar. Desde una máquina con jig: jig start en ese tronco y allí jig graft. %s")
	ProyectoBaseBLlevarCerrado       = t("That trunk is closed: it takes no changes and can’t be reopened. GET …/changes/{tx}/graft (in jh, “cambio llevar” without --a) says where it can go.", "Ese tronco está cerrado y no admite cambios, ni se reabre. GET …/changes/{tx}/graft (en jh, «cambio llevar» sin --a) dice a cuáles puede ir.")
	ProyectoBaseBLlevarCambioDestino = t("The target trunk changed while backporting and jig couldn’t merge it. Nothing was saved: try again.", "El tronco de destino cambió mientras se llevaba y jig no pudo unirlo. No se guardó nada: vuelve a intentarlo.")
	ProyectoBaseBLlevarComprobacion  = idioma.Nuevo1[string]("jig didn’t land the change: the project’s check command failed on the target trunk. Backport it from a folder (jig start \"task\" --trunk <trunk>, jig graft), fix what it says there and land it with jig land. %s", "jig no entró el cambio: el comando de comprobación del proyecto falló en el tronco de destino. Llévalo desde una carpeta (jig start \"tarea\" --trunk <tronco>, jig graft), arregla allí lo que dice y entra con jig land. %s")
	ProyectoBaseBLlevarProhibido     = idioma.Nuevo1[string]("jig won’t let this change land: %s", "jig no deja entrar este cambio: %s")
	ProyectoBaseBLlevarOcupado       = t("jig is busy with other changes. Wait a few seconds and try again.", "jig está ocupado con otros cambios. Espera unos segundos e inténtalo otra vez.")
	ProyectoBaseBLlevarRechazo       = idioma.Nuevo1[string]("jig rejected the graft: %s", "jig rechazó el injerto: %s")
	ProyectoBaseBLlevarSinPropuesta  = t("That proposal doesn’t exist.", "No existe esa propuesta.")
	ProyectoBaseBLlevarNoSePuede     = idioma.Nuevo1[string]("Can’t do that: %s.", "No se puede: %s.")
	ProyectoBaseBLlevarArchivado     = t("The project is archived: it’s read-only.", "El proyecto está archivado: es de solo lectura.")
	ProyectoBaseBLlevarSinUnir       = idioma.Nuevo1[int]("Proposal #%d was closed without merging: there’s nothing to backport.", "La propuesta #%d se cerró sin unir: no hay nada que llevar.")
	ProyectoBaseBLlevarSoloPrincipal = t("Only proposals to principal can be backported to other trunks.", "Solo se llevan a otros troncos las propuestas a principal.")
	ProyectoBaseBLlevarDiTroncos     = t("Say which trunks to backport it to.", "Di a qué troncos hay que llevarla.")
	ProyectoBaseBLlevarMaxTroncos    = idioma.Nuevo1[int]("At most %d trunks at a time.", "Como mucho %d troncos de una vez.")
	ProyectoBaseBLlevarNadaPedido    = idioma.Nuevo1[string]("There’s nothing requested for %q that can be removed.", "No hay nada pedido para %q que se pueda quitar.")

	ProyectoBaseBLlevarProyectoArchivado = t("the project is archived", "el proyecto está archivado")
	ProyectoBaseBLlevarTroncoCerrado     = t("the trunk is closed or no longer exists", "el tronco está cerrado o ya no existe")
	ProyectoBaseBLlevarSinContestar      = t("jig didn’t answer or failed.", "jig no contestó o falló.")
	ProyectoBaseBLlevarDiasProbando      = t(" It was retried for days and nothing changed: ask again when possible.", " Se probó durante días y seguía igual: pídelo otra vez cuando se pueda.")
	ProyectoBaseBLlevarRetirada          = t("the zone approval was withdrawn without being reviewed", "la aprobación de la zona se retiró sin revisarla")
	ProyectoBaseBLlevarRechazada         = t("the zone approval was rejected", "se rechazó la aprobación de la zona")
	ProyectoBaseBLlevarBloqueada         = t("it was approved but couldn’t land on the trunk", "se aprobó y no pudo entrar en el tronco")
	ProyectoBaseBLlevarSinAprobar        = t("the trunk was closed before it was approved", "el tronco se cerró sin que se aprobara")
	ProyectoBaseBLlevarChoqueArchivos    = idioma.Nuevo2[any, any]("it clashes with what that trunk has in %v. Nothing landed; backport it from a machine with jig: jig graft principal@%v.", "choca con lo que tiene ese tronco en %v. No entró nada; llévalo desde una máquina con jig: jig graft principal@%v.")
	ProyectoBaseBLlevarYMas              = idioma.Nuevo1[any]("and %v more", "y %v más")

	ProyectoBaseBLlevarPorQue = t("why it’s being backported", "por qué se lleva")
	ProyectoBaseBLlevarTarea  = idioma.Nuevo2[uint64, string]("Backport @%d to %s", "Llevar @%d a %s")
	ProyectoBaseBLlevarEntra  = t("# go into the folder it prints", "# entra en la carpeta que imprime")
	ProyectoBaseBLlevarEdita  = t("# edit the files that clash", "# edita los archivos que chocan")
	ProyectoBaseBLlevarRuta   = t("<path>", "<ruta>")
)

// mantenimiento
var ProyectoBaseBMantenimiento = t("The installation is under maintenance: for now it’s read-only.", "La instalación está en mantenimiento: por ahora solo se puede leer.")

// md: lo que pinta el renderizador de Markdown (md.EnIdioma)
var (
	ProyectoBaseBCarOculto        = t("Invisible character: it isn’t copied", "Carácter que no se ve: no se copia")
	ProyectoBaseBCodigoCopiado    = t("Code copied", "Código copiado")
	ProyectoBaseBCopiarBloque     = t("Copy this block", "Copiar este bloque")
	ProyectoBaseBFormulaFallo     = t("This formula couldn’t be drawn", "No se pudo dibujar esta fórmula")
	ProyectoBaseBAlertaNota       = t("Note", "Nota")
	ProyectoBaseBAlertaConsejo    = t("Tip", "Consejo")
	ProyectoBaseBAlertaImportante = t("Important", "Importante")
	ProyectoBaseBAlertaAviso      = t("Warning", "Aviso")
	ProyectoBaseBAlertaPrecaucion = t("Caution", "Precaución")
	ProyectoBaseBDetalles         = t("Details", "Detalles")
	ProyectoBaseBVerOriginal      = t("See the original text", "Ver el texto original")
	ProyectoBaseBTextoGrande      = t("This text is too big or costly to render: it’s shown without formatting.", "Este texto es demasiado grande o costoso de pintar: se muestra sin formato.")
	ProyectoBaseBTextoOcupado     = t("The server is busy and couldn’t render this text: reload in a few seconds.", "El servidor está ocupado y no pudo pintar este texto: recarga en unos segundos.")
	ProyectoBaseBTextoHondo       = t("From here on there are too many nested blocks (lists, quotes or collapsibles): the rest is shown without formatting.", "Desde aquí hay demasiados bloques unos dentro de otros (listas, citas o desplegables): el resto se muestra sin formato.")
	ProyectoBaseBSinFormato       = t("It couldn’t be shown with formatting.", "No se pudo mostrar con formato.")
	ProyectoBaseBSoloPrincipio    = t("Only the beginning is shown.", "Solo se ve el principio.")
	ProyectoBaseBVerArchivo       = t("See the whole file", "Ver el archivo completo")
	ProyectoBaseBSinFormulas      = t("The formulas weren’t drawn and are shown as text.", "Las fórmulas no se dibujaron y se muestran como texto.")
	ProyectoBaseBIrNota           = t("Go to note", "Ir a la nota")
	ProyectoBaseBVolverTexto      = t("Back to the text", "Volver al texto")
	ProyectoBaseBSinAnalizar      = t("This file couldn’t be parsed.", "No se pudo analizar este archivo.")
)

// ProyectoBaseBEmoji son los nombres que lee un lector de pantalla de cada `:nombre:` (md/emoji.go).
var ProyectoBaseBEmoji = []idioma.Texto{
	t("celebration", "celebración"), t("rocket", "cohete"), t("sparkles", "destellos"), t("fire", "fuego"), t("bug", "bicho"),
	t("done", "hecho"), t("check mark", "marca de verificación"), t("error", "error"), t("warning", "aviso"), t("eyes", "ojos"),
	t("like", "me gusta"), t("dislike", "no me gusta"), t("heart", "corazón"), t("memo", "nota"), t("idea", "idea"),
	t("under construction", "en obras"), t("lock", "candado"), t("lightning", "rayo"), t("explosion", "explosión"), t("hammer", "martillo"),
	t("wrench", "llave"), t("package", "paquete"), t("books", "libros"), t("question", "pregunta"), t("pointing", "señalando"),
	t("thanks", "gracias"), t("applause", "aplauso"), t("thinking", "pensando"), t("smile", "sonrisa"), t("wink", "guiño"),
	t("relief", "alivio"), t("crying", "llanto"), t("hundred", "cien"), t("alarm", "alarma"), t("recycle", "reciclar"),
	t("wastebasket", "papelera"), t("magnifying glass", "lupa"), t("link", "enlace"), t("star", "estrella"), t("strength", "fuerza"),
	t("handshake", "acuerdo"), t("broom", "escoba"), t("robot", "robot"), t("palette", "paleta"), t("snail", "caracol"),
	t("turtle", "tortuga"), t("laughing", "risa"), t("shrug", "ni idea"),
	t("pencil", "lápiz"), t("computer", "computadora"), t("cloud", "nube"), t("floppy disk", "disquete"), t("coffee", "café"),
	t("gear", "engranaje"), t("book", "libro"), t("arrow", "flecha"), t("globe", "globo terráqueo"),
}

// mensaje
var (
	ProyectoBaseBSinMotivo    = t("No reason", "Sin motivo")
	ProyectoBaseBCorreoOculto = t("(email hidden)", "(correo oculto)")
)

// motivo
var (
	ProyectoBaseBMotivoGenerico    = t("Something failed on the server. Try again; if it keeps happening, tell whoever administers this installation.", "Algo falló en el servidor. Prueba otra vez; si se repite, avisa a quien administra esta instalación.")
	ProyectoBaseBMotivoSinCopia    = t("jighub can’t read the project’s git copy. Tell whoever administers this installation.", "jighub no puede leer la copia git del proyecto. Avisa a quien administra esta instalación.")
	ProyectoBaseBMotivoGit         = t("git failed. Resume to try again.", "git falló. Reanuda para probar otra vez.")
	ProyectoBaseBMotivoSinHablar   = t("Couldn’t talk to the git server. It retries on its own; you can also resume by hand.", "No se pudo hablar con el servidor de git. Se reintenta solo; también puedes reanudar a mano.")
	ProyectoBaseBMotivoSinEjecutar = t("Couldn’t run git on the server.", "No se pudo ejecutar git en el servidor.")
	ProyectoBaseBMotivoSinContar   = t("Couldn’t count the commits.", "No se pudo contar las confirmaciones.")
	ProyectoBaseBMotivoSinClon     = t("Couldn’t prepare the mirror clone.", "No se pudo preparar el clon del espejo.")
	ProyectoBaseBMotivoSinConexion = t("Couldn’t prepare the mirror connection.", "No se pudo preparar la conexión del espejo.")
	ProyectoBaseBMotivoSinHistoria = t("Couldn’t read the source’s history.", "No se pudo leer la historia del origen.")
	ProyectoBaseBMotivoSinLeer     = t("Couldn’t read a commit from the source.", "No se pudo leer una confirmación del origen.")
	ProyectoBaseBMotivoSinPreparar = t("Couldn’t prepare a commit from the source.", "No se pudo preparar una confirmación del origen.")
	ProyectoBaseBMotivoSinEstado   = t("Couldn’t read the project’s current state.", "No se pudo leer el estado actual del proyecto.")
	ProyectoBaseBMotivoSinMirar    = t("Couldn’t look at the repository.", "No se pudo mirar el repositorio.")
)

// netguard
var ProyectoBaseBRedInterna = t("the address is on an internal network", "la dirección es de una red interna")

// openapi
var (
	ProyectoBaseBNoOpenAPI   = t("not an OpenAPI description", "no es una descripción OpenAPI")
	ProyectoBaseBSinEtiqueta = t("No tag", "Sin etiqueta")
)

// ocultos
var ProyectoBaseBOculto = t("Hidden character", "Carácter oculto")

// pathwatch
var ProyectoBaseBRutaMala = t("That path isn’t valid: type the path of a file or folder, like src/web or docs/API.md.", "esa ruta no vale: escribe la de un archivo o una carpeta, como src/web o docs/API.md")

// ProyectoBaseBTopeRutas es el tope de rutas seguidas; solo se llama al declarar el error.
func ProyectoBaseBTopeRutas(porProyecto, total int) idioma.Texto {
	return t(fmt.Sprintf("You reached the limit of followed paths (%d per project and %d in total): remove one before adding another.", porProyecto, total),
		fmt.Sprintf("llegaste al tope de rutas seguidas (%d por proyecto y %d en total): quita alguna antes de añadir otra", porProyecto, total))
}

// porque
var (
	ProyectoBaseBNadieHaPedido     = t("No agent has asked for a task in the last 24 hours.", "Ningún agente ha pedido tarea en las últimas 24 horas.")
	ProyectoBaseBPuedeTomarla      = t("it can take it: it gets it when it asks again, unless it’s given another one first", "puede tomarla: la recibe cuando vuelva a pedir, si antes no le toca otra")
	ProyectoBaseBPuedeSinRecibir   = t("it can take it and hasn’t received it yet", "puede tomarla y aún no la ha recibido")
	ProyectoBaseBAdemas            = idioma.Nuevo1[string]("Also: %s.", "Además: %s.")
	ProyectoBaseBMasAgentes        = idioma.Nuevo1[int]("And %d more of your agents.", "Y %d agentes tuyos más.")
	ProyectoBaseBAgenteAjeno       = t("Another person’s agent", "Un agente de otra persona")
	ProyectoBaseBAgentesAjenos     = idioma.Nuevo1[int]("%d agents of other people", "%d agentes de otras personas")
	ProyectoBaseBSinAcceso         = t("lost access to this project: it gets no tasks", "perdió el acceso a este proyecto: no se le reparte")
	ProyectoBaseBCuentaOff         = t("its account is deactivated", "su cuenta está desactivada")
	ProyectoBaseBConCuentaOff      = t("with the account deactivated", "con la cuenta desactivada")
	ProyectoBaseBEstaEnPausa       = t("it’s paused", "está en pausa")
	ProyectoBaseBEnPausa           = t("paused", "en pausa")
	ProyectoBaseBFueraHorario      = t("outside its working hours", "fuera de su horario")
	ProyectoBaseBConTope           = t("with an agent limit reached", "con un tope de agente alcanzado")
	ProyectoBaseBCortacircuitos    = idioma.Nuevo1[string]("stopped by the circuit breaker: %s", "frenado por el cortacircuitos: %s")
	ProyectoBaseBConCortacircuitos = t("with the circuit breaker on", "con el cortacircuitos puesto")
	ProyectoBaseBConParada         = t("with the stop on or the budget used up", "con la parada puesta o el presupuesto agotado")
	ProyectoBaseBConMaximo         = t("with the maximum number of tasks held at once", "con el máximo de tareas tomadas a la vez")
)

// quota
var (
	ProyectoBaseBCuotaMiembros    = t("members", "miembros")
	ProyectoBaseBCuotaProyectos   = t("projects", "proyectos")
	ProyectoBaseBCuotaAgentes     = t("agents", "agentes")
	ProyectoBaseBCuotaTokens      = t("tokens per person", "tokens por persona")
	ProyectoBaseBCuotaEspacio     = t("storage", "almacenamiento")
	ProyectoBaseBCuotaAuditoria   = t("audit retention", "retención de la auditoría")
	ProyectoBaseBCuotaEjecuciones = t("runs per month", "ejecuciones al mes")
	ProyectoBaseBDias             = t("days", "días")
	ProyectoBaseBInstalacionLlena = t("there’s no room left on the server: the installation reached its storage limit and takes no new content for now. Yours isn’t touched; try again later or tell whoever administers it", "no queda sitio en el servidor: la instalación llegó a su tope de almacenamiento y por ahora no entra contenido nuevo. Lo tuyo no se toca; vuelve a probar más tarde o avisa a quien la administra")
	ProyectoBaseBSinEspacio       = idioma.Nuevo3[string, string, string]("Out of space: this project’s owner already uses %s of %s across code, history, the copy for git clone, attachments and packages%s. To make room, delete attachments, remove package versions or delete the copy of your closed or merged proposals (Settings → Your work → Storage). If you delete a project, the copy kept of it still counts until it expires; the code, its history and the copy for git clone only go down by deleting the project (removing files frees nothing). You can still read, clone, download and delete; nothing is deleted on its own.", "No queda espacio: el dueño de este proyecto ya ocupa %s de %s entre código, historial, copia para git clone, adjuntos y paquetes%s. Para hacer sitio borra adjuntos, retira versiones de paquetes o borra la copia de tus propuestas cerradas o unidas (Ajustes → Tu trabajo → Espacio). Si borras un proyecto, la copia que se guarda de él sigue contando hasta que caduca; el código, su historial y la copia para git clone solo bajan al borrar el proyecto (quitar archivos no libera). Se puede seguir leyendo, clonando, descargando y borrando; nada se borra solo.")
	ProyectoBaseBYNecesita        = idioma.Nuevo1[string](" and this needs %s more", " y esto necesita %s más")
	ProyectoBaseBAdminFijo        = idioma.Nuevo1[string]("The installation administrator set this organization’s limit at %s", "El administrador de la instalación fijó el límite de esta organización en %s")
	ProyectoBaseBAdminFijoMes     = idioma.Nuevo1[int](" and %d have already run this month. The quota resets on the 1st (UTC); ask them to raise it if it can’t wait.", " y este mes ya van %d. El cupo vuelve el día 1 (UTC); pídele que lo suba si no puede esperar.")
	ProyectoBaseBPlanPermite      = idioma.Nuevo2[string, string]("The %s plan allows %s", "El plan %s permite %s")
	ProyectoBaseBPlanMes          = idioma.Nuevo1[int](" and %d have already run this month. The quota resets on the 1st (UTC); ask for a bigger plan if it can’t wait (see “Organization → Plan & deletion → Plan and billing”).", " y este mes ya van %d. El cupo vuelve el día 1 (UTC); pide un plan mayor si no puede esperar (mira «Organización → Plan y borrado → Plan y facturación»).")
	ProyectoBaseBAdminFijoTokens  = idioma.Nuevo2[string, int](" and %s already has %d. Revoke one or ask them to raise it.", " y %s ya tiene %d. Revoca alguno o pídele que lo suba.")
	ProyectoBaseBPlanTokens       = idioma.Nuevo2[string, int](" and %s already has %d. Revoke one or ask for a bigger plan (see “Organization → Plan & deletion → Plan and billing”).", " y %s ya tiene %d. Revoca alguno o pide un plan mayor (mira «Organización → Plan y borrado → Plan y facturación»).")
	ProyectoBaseBAdminFijoUsados  = idioma.Nuevo2[int, string](" and %d are already used.%s Ask them to raise it or free some up.", " y ya se usan %d.%s Pídele que lo suba o libera cupo.")
	ProyectoBaseBPlanUsados       = idioma.Nuevo2[int, string](" and %d are already used.%s Free some up or ask for a bigger plan (see “Organization → Plan & deletion → Plan and billing”).", " y ya se usan %d.%s Libera cupo o pide un plan mayor (mira «Organización → Plan y borrado → Plan y facturación»).")
	ProyectoBaseBNoEsEsperar      = t(" Waiting won’t help.", " No es cuestión de esperar.")
	ProyectoBaseBNMiembros        = idioma.Nuevo1[int]("%d members (pending invitations count too)", "%d miembros (las invitaciones pendientes también cuentan)")
	ProyectoBaseBNTokens          = idioma.Nuevo1[int]("%d active tokens per person", "%d tokens vigentes por persona")
	ProyectoBaseBNEspacio         = idioma.Nuevo1[int]("%d MB of space", "%d MB de espacio")
	ProyectoBaseBNDiasAuditoria   = idioma.Nuevo1[int]("%d days of audit log", "%d días de auditoría")
	ProyectoBaseBNEjecuciones     = idioma.Nuevo1[int]("%d task runs per month", "%d ejecuciones de tareas al mes")
	ProyectoBaseBLimiteNumero     = t("The limit is a number from 0 up, or “unlimited”.", "El límite es un número de 0 en adelante, o «ilimitado».")
	ProyectoBaseBRecursoNoExiste  = idioma.Nuevo1[string]("That resource doesn’t exist. Available: %s.", "Ese recurso no existe. Los que hay: %s.")
	ProyectoBaseBLimiteRango      = idioma.Nuevo1[int]("The limit goes from 0 to %d; for no limit, “unlimited”.", "El límite va de 0 a %d; para no limitar, «ilimitado».")
	ProyectoBaseBNotaLarga        = idioma.Nuevo1[int]("The note allows at most %d characters.", "La nota admite %d caracteres como mucho.")
)

// reemplazo
var (
	ProyectoBaseBFaltaBuscar      = t("Missing find, the text to search for.", "Falta find, el texto que buscar.")
	ProyectoBaseBBuscarLargo      = idioma.Nuevo1[int]("The search text allows at most %d bytes.", "Lo que se busca admite hasta %d bytes.")
	ProyectoBaseBBuscarUnaLinea   = t("The search text is a single line.", "Lo que se busca es de una sola línea.")
	ProyectoBaseBBuscarNoTexto    = t("The search text isn’t text.", "Lo que se busca no es texto.")
	ProyectoBaseBNuevoLargo       = idioma.Nuevo1[int]("The new text allows at most %d bytes.", "El texto nuevo admite hasta %d bytes.")
	ProyectoBaseBNuevoNoTexto     = t("The new text isn’t text.", "El texto nuevo no es texto.")
	ProyectoBaseBMaxArchivos      = idioma.Nuevo1[int]("You can pick up to %d files.", "Se eligen hasta %d archivos.")
	ProyectoBaseBModo             = t("mode is “wildcard”, “regex” or empty (literal text).", "mode es «wildcard», «regex» o nada (texto tal cual).")
	ProyectoBaseBMismoTexto       = t("The new text is the same as the search text: nothing would change.", "El texto nuevo es el mismo que se busca: no cambiaría nada.")
	ProyectoBaseBNoBuscaTexto     = t("That text can’t be searched for.", "No se puede buscar ese texto.")
	ProyectoBaseBFaltaExpresion   = t("Missing find, the expression to search for.", "Falta find, la expresión que buscar.")
	ProyectoBaseBExtremos         = t("With wildcards, the pattern starts and ends with text, not with “*”.", "Con comodines, el patrón empieza y acaba con texto, no con «*».")
	ProyectoBaseBDosAsteriscos    = t("Two “*” in a row mean nothing: keep one.", "Dos «*» seguidos no dicen nada: deja uno.")
	ProyectoBaseBMaxAsteriscos    = idioma.Nuevo1[int]("Up to %d “*” fit.", "Caben hasta %d «*».")
	ProyectoBaseBSoloEspacios     = t("The pattern needs something besides spaces and “*”.", "El patrón necesita algo más que espacios y «*».")
	ProyectoBaseBNoBuscaPatron    = t("That pattern can’t be searched for.", "No se puede buscar ese patrón.")
	ProyectoBaseBNoExisteGrupo    = idioma.Nuevo2[int, int]("$%d doesn’t exist: the pattern has %d.", "$%d no existe: el patrón tiene %d.")
	ProyectoBaseBMaxReferencias   = idioma.Nuevo1[int]("Up to %d $1…$9 references fit.", "Caben hasta %d referencias $1…$9.")
	ProyectoBaseBMaxGlobs         = idioma.Nuevo1[int]("Up to %d path patterns fit.", "Caben hasta %d patrones de ruta.")
	ProyectoBaseBGlobLargo        = idioma.Nuevo2[int, int]("A path pattern allows at most %d bytes and %d folders.", "Un patrón de ruta admite hasta %d bytes y %d carpetas.")
	ProyectoBaseBReemplazarPor    = idioma.Nuevo2[string, string]("Replace “%s” with “%s”", "Reemplazar «%s» por «%s»")
	ProyectoBaseBQuitar           = idioma.Nuevo1[string]("Remove “%s”", "Quitar «%s»")
	ProyectoBaseBReemplazarNota   = idioma.Nuevo3[int, int, uint64]("Find and replace: %d matches in %d files, computed on @%d.", "Buscar y reemplazar: %d coincidencias en %d archivos, calculado sobre @%d.")
	ProyectoBaseBLoteSinTiempo    = t("There wasn’t time in this request: repeat it with the same key.", "No dio tiempo en esta petición: repítela con la misma clave.")
	ProyectoBaseBLoteNoCabe       = t("It doesn’t fit in the number of files a batch allows: do it in another batch.", "No cabe en los archivos que admite un lote: hazlo en otro lote.")
	ProyectoBaseBLoteMaxProyectos = t("The batch already has the maximum number of projects: do it in another batch.", "El lote ya tiene el máximo de proyectos: hazlo en otro lote.")
)

// relwatch
var (
	ProyectoBaseBMarcadorBarra    = t("Marker names have no “/”: to follow a family, use a pattern like entorno-* or entorno.*", "Los nombres de marcador no llevan «/»: para seguir una familia usa un patrón como entorno-* o entorno.*")
	ProyectoBaseBMarcadorNoExiste = t("There’s no moving marker with that name: check the existing ones, or use a pattern with “*” (for example entorno-*).", "No hay un marcador móvil con ese nombre: mira los que hay, o usa un patrón con «*» (por ejemplo entorno-*).")
)

// ProyectoBaseBTopeAvisos es el tope de avisos; solo se llama al declarar el error.
func ProyectoBaseBTopeAvisos(marcadores, total int) idioma.Texto {
	return t(fmt.Sprintf("You reached the notification limit (%d markers per project and %d notifications in total): remove one before adding another.", marcadores, total),
		fmt.Sprintf("llegaste al tope de avisos (%d marcadores por proyecto y %d avisos en total): quita alguno antes de añadir otro", marcadores, total))
}

// replies
var (
	ProyectoBaseBRespuestaTitulo   = t("The title must be 1 to 60 characters.", "el título debe tener entre 1 y 60 caracteres")
	ProyectoBaseBRespuestaTexto    = t("The text must be 1 to 4000 characters.", "el texto debe tener entre 1 y 4000 caracteres")
	ProyectoBaseBRespuestaRepetida = t("You already have a saved reply with that title.", "ya tienes una respuesta guardada con ese título")
	ProyectoBaseBRespuestaTope     = t("You reached the limit of 50 saved replies: delete one to create another.", "llegaste al máximo de 50 respuestas guardadas: borra alguna para crear otra")
	ProyectoBaseBRespuestaNoExiste = t("That saved reply doesn’t exist.", "esa respuesta guardada no existe")
	ProyectoBaseBPlantillaRepetida = t("There’s already a template with that title.", "ya hay una plantilla con ese título")
	ProyectoBaseBPlantillaTope     = t("The limit of 100 templates was reached: delete one to create another.", "se llegó al máximo de 100 plantillas: borra alguna para crear otra")
	ProyectoBaseBPlantillaNoExiste = t("That template doesn’t exist.", "esa plantilla no existe")
)

// reservas
var (
	ProyectoBaseBNombreEnUso = t("That name is already in use.", "ese nombre ya está en uso")
	ProyectoBaseBEnfriando   = t("That name was deleted a few minutes ago and can’t be used again yet, so that no permission granted to the deleted project applies to the new one. Wait six minutes or choose another. Nothing was created.", "Ese nombre se borró hace unos minutos y todavía no se puede volver a usar, para que ningún permiso dado al proyecto borrado valga en el nuevo. Espera seis minutos o elige otro. No se creó nada.")
)

// review
var (
	ProyectoBaseBRevisionLote      = t("Choose how to send the review: comment, reviewed or with concerns.", "elige cómo enviar la revisión: comentar, revisado o con reparos")
	ProyectoBaseBCambioPropio      = t("This change is partly yours (you wrote it, put something in it, or an agent of yours or one you launched with your token did): the ok comes from someone else. You can still raise a concern and mark files as viewed.", "este cambio es en parte tuyo (lo escribiste, pusiste algo en él o lo hizo un agente tuyo o que lanzaste con tu token): el visto bueno lo da otra persona. Sí puedes dejar un reparo y marcar archivos como vistos")
	ProyectoBaseBRevisorConParte   = t("That person or agent took part in this change and can’t give it the ok: ask someone else to review it.", "esa persona o agente tiene parte en este cambio y no puede darle el visto bueno: pídele la revisión a otra")
	ProyectoBaseBRevisionEstado    = t("The review state must be ok or concern.", "el estado de la revisión debe ser ok o concern")
	ProyectoBaseBExplicaReparo     = t("Explain the concern: what you see and what you expected.", "explica el reparo: qué ves y qué esperabas")
	ProyectoBaseBSinCambio         = t("That change doesn’t exist on the trunk.", "ese cambio no existe en el tronco")
	ProyectoBaseBReparoCerrado     = t("That concern is already resolved or doesn’t exist.", "ese reparo ya está resuelto o no existe")
	ProyectoBaseBNadaQueRetirar    = t("You have no current ok on this change. A concern isn’t withdrawn: if you left it by mistake, resolve it and say why.", "no tienes un visto bueno vigente en este cambio. Un reparo no se retira: si lo dejaste por error, resuélvelo y di por qué")
	ProyectoBaseBReparoAjeno       = t("An agent only closes the concerns it raised: reply to this one in the change’s conversation (“fixed in @N”), which notifies whoever raised it, and that person or agent, or someone else with permission, closes it.", "un agente solo cierra los reparos que puso él: en este contesta en la conversación del cambio («corregido en @N»), eso avisa a quien lo puso y lo cierra esa persona o agente, u otra persona con permiso")
	ProyectoBaseBRutaNoEsDelCambio = t("That path isn’t a file of the change.", "esa ruta no es un archivo del cambio")
	ProyectoBaseBConReparos        = idioma.NuevoPlural("With %s concern", "With %s concerns", "Con %s reparo", "Con %s reparos")
	ProyectoBaseBRevisado          = t("Reviewed", "Revisado")
	ProyectoBaseBReparosResueltos  = t("Concerns resolved", "Reparos resueltos")
	ProyectoBaseBSoloAgente        = t("Only an agent reviewed it", "Solo la revisó un agente")
	ProyectoBaseBSinRevisar        = t("Not reviewed by anyone else", "Sin revisar por otra persona")
)

// rutaperdida
var (
	ProyectoBaseBCarpetaMovida  = idioma.Nuevo2[string, string]("The folder moved in %s: it’s now %s.", "La carpeta se movió en %s: ahora es %s.")
	ProyectoBaseBRutaMovida     = idioma.Nuevo2[string, string]("%s moved it: it’s now at %s.", "%s lo movió: ahora está en %s.")
	ProyectoBaseBCarpetaQuitada = idioma.Nuevo2[string, string]("%s removed the last thing in that folder; how it was is in %s.", "%s quitó lo último que había en esa carpeta; como estaba se ve en %s.")
	ProyectoBaseBRutaBorrada    = idioma.Nuevo2[string, string]("%s deleted it; the last version is in %s.", "%s lo borró; la última versión está en %s.")
	ProyectoBaseBRutaCreada     = idioma.Nuevo1[string]("It was created later, in %s.", "Se creó después, en %s.")
	ProyectoBaseBRutaParecida   = idioma.Nuevo1[string]("With a similar name: %s.", "Con un nombre parecido: %s.")
)

// secciones
var (
	ProyectoBaseBSeccionIssues      = t("Issues", "Issues")
	ProyectoBaseBSeccionWiki        = t("Wiki", "Wiki")
	ProyectoBaseBSeccionDiscusiones = t("Discussions", "Discusiones")
	ProyectoBaseBSeccionSoloLectura = idioma.Nuevo1[string]("The %s section of this project is read-only: you can read it, not write to it. A project administrator can change that in Settings → General → Advanced → Sections.", "La sección %s de este proyecto está en solo lectura: se lee, no se escribe. Lo cambia quien administra el proyecto, en Ajustes → General → Avanzado → Secciones.")
)

// secreports
var (
	ProyectoBaseBReporteNoExiste    = t("That report doesn’t exist or you can’t see it.", "ese reporte no existe o no lo puedes ver")
	ProyectoBaseBReporteCambio      = t("The report changed state while you were looking at it: reload the page.", "el reporte cambió de estado mientras lo mirabas: recarga la página")
	ProyectoBaseBReporteFalta       = idioma.Nuevo1[string]("Fill in %s.", "Falta %s.")
	ProyectoBaseBReporteNoGuardable = idioma.Nuevo1[string]("There are characters in %s that can’t be saved.", "Hay caracteres que no se pueden guardar en %s.")
	ProyectoBaseBReporteLargo       = idioma.Nuevo1[string]("It’s too long: shorten %s.", "Es demasiado largo: acorta %s.")
	ProyectoBaseBElTitulo           = t("the title", "el título")
	ProyectoBaseBLaExplicacion      = t("the explanation", "la explicación")
	ProyectoBaseBLasVersiones       = t("the affected versions", "las versiones afectadas")
	ProyectoBaseBElMensaje          = t("the message", "el mensaje")
	ProyectoBaseBElMotivo           = t("the reason", "el motivo")
	ProyectoBaseBElTituloAviso      = t("the advisory title", "el título del aviso")
	ProyectoBaseBElTextoAviso       = t("the advisory text", "el texto del aviso")
	ProyectoBaseBReporteCupo        = idioma.Nuevo2[int, string]("You reached the limit of %d security reports to this project in 24 hours. Continue in one of them or try again in %s.", "Llegaste al máximo de %d reportes de seguridad a este proyecto en 24 horas. Sigue en uno de ellos o vuelve a intentarlo dentro de %s.")
	ProyectoBaseBReporteSinAtender  = t("This project has too many unanswered reports. Contact its maintainers some other way.", "Este proyecto tiene demasiados reportes sin atender. Escribe a quien lo mantiene por otro medio.")
	ProyectoBaseBConversacionLlena  = t("This conversation reached its message limit.", "Esta conversación llegó a su tope de mensajes.")
	ProyectoBaseBArregloEsNumero    = t("The change that fixes it is a number, like 42.", "El cambio que lo arregla es un número, como 42.")
)

// sobrecarga
var (
	ProyectoBaseBCuentaOcupada   = idioma.Nuevo2[int, string]("Your account (with its agents and tokens) already has %d heavy code queries running, which is its maximum. Wait %s and repeat it; run fewer at once.", "Tu cuenta (con sus agentes y tokens) ya tiene %d consultas pesadas de código en marcha, que es su máximo. Espera %s y repítela; lanza menos a la vez.")
	ProyectoBaseBServidorOcupado = idioma.Nuevo1[string]("The server is busy with other heavy code queries. Wait %s and repeat it.", "El servidor está ocupado con otras consultas pesadas de código. Espera %s y repítela.")
	ProyectoBaseBConsultaCortada = idioma.Nuevo1[string]("The query took longer than %s and was cut off. Narrow it (with path, ref, lang or a shorter range) and repeat it.", "La consulta pasó de %s y se cortó. Estréchala (con path, ref, lang o un rango más corto) y repítela.")
)

// stl, subidas
var (
	ProyectoBaseBNoSTL       = t("not an STL: neither binary nor text with triangles", "no es un STL: ni binario ni de texto con triángulos")
	ProyectoBaseBPiezaGrande = t("the part is over the limit for drawing it", "la pieza pasa del tope para dibujarla")
	ProyectoBaseBSubidas     = idioma.Nuevo1[int]("You already have %d uploads in progress, the most allowed at once per account. Wait for one to finish and try again.", "Ya tienes %d subidas en marcha, que es el máximo a la vez por cuenta. Espera a que termine alguna y vuelve a intentarlo.")
)

// symbols: por qué una llamada es solo posible
var (
	ProyectoBaseBSinIndexar      = t("there may be another definition with that name that isn’t indexed", "puede haber otra definición con ese nombre sin indexar")
	ProyectoBaseBVariasDefs      = t("there are several definitions with that name", "hay varias definiciones con ese nombre")
	ProyectoBaseBTipoDesconocido = t("the value’s type is unknown", "no se sabe de qué tipo es el valor")
	ProyectoBaseBSoloClase       = t("only reachable from its class or one that inherits it", "solo llega desde su clase o una que la herede")
	ProyectoBaseBNoImporta       = t("the file doesn’t import that name from there", "el archivo no importa ese nombre de ahí")
	ProyectoBaseBThisJS          = t("in JavaScript `this` depends on how it’s called", "en JavaScript `this` depende de cómo se llame")
	ProyectoBaseBSobreAlgo       = t("it’s called on something: it may not be this function", "se llama sobre algo: puede no ser esta función")
	ProyectoBaseBTipoDeducido    = t("the value’s type is inferred, not written", "el tipo del valor se deduce, no está escrito")
	ProyectoBaseBPareceTipo      = idioma.Nuevo1[string]("the value looks like type %s", "el valor parece de tipo %s")
	ProyectoBaseBImportConPunto  = t("it comes through a dot import", "llega por una importación con punto")
	ProyectoBaseBRaizDudosa      = t("it’s unknown whether that path is the root of this project", "no se sabe si esa ruta es la raíz de este proyecto")
	ProyectoBaseBEsTipo          = idioma.Nuevo1[string]("the value is of type %s (which may be an interface or embed it)", "el valor es de tipo %s (puede ser una interfaz o embeberlo)")
	ProyectoBaseBDiCual          = t("there are several definitions with that name: say which one (path and line)", "hay varias definiciones con ese nombre: di cuál (ruta y línea)")
)

// tabular
var (
	ProyectoBaseBNoEsTabla    = t("not a valid table", "no es una tabla válida")
	ProyectoBaseBTablaGrande  = t("it’s too wide or too long to view as a table", "es demasiado ancha o demasiado larga para verla como tabla")
	ProyectoBaseBArchivoVacio = t("the file is empty", "el archivo está vacío")
	ProyectoBaseBComilla      = t("an unclosed quote swallowed the rest of the file", "una comilla sin cerrar se tragó el resto del archivo")
	ProyectoBaseBTabulador    = t("tab", "tabulador")
	ProyectoBaseBPuntoYComa   = t("semicolon", "punto y coma")
	ProyectoBaseBBarra        = t("vertical bar", "barra vertical")
	ProyectoBaseBComa         = t("comma", "coma")
)

// trunks
var (
	ProyectoBaseBMarcadorReservado  = idioma.Nuevo1[string]("“%s” is a marker set by the jig server", "«%s» es un marcador que pone el servidor de jig")
	ProyectoBaseBNombreMarcador     = t("the marker name starts with a letter and uses lowercase letters, numbers and . _ - (up to 64 characters)", "el nombre del marcador empieza con una letra y usa minúsculas, números y . _ - (hasta 64 caracteres)")
	ProyectoBaseBMarcadorServidor   = t("The server sets it; it isn’t created or moved by hand.", "Lo pone el servidor, no se crea ni se mueve a mano.")
	ProyectoBaseBDiPorQue           = t("say why: the reason stays in the marker’s history", "di por qué: el motivo queda en la historia del marcador")
	ProyectoBaseBFijoOMovil         = t("the marker is fixed (it doesn’t move, it works as a version) or moving", "el marcador es fijo (no se mueve, sirve de versión) o móvil")
	ProyectoBaseBFaltaNApunta       = t("missing the @N it points to", "falta el @N al que apunta")
	ProyectoBaseBNombreUsado        = idioma.Nuevo1[string]("The name @%s was already used and can’t be used again, even if its marker was deleted. Choose another name.", "El nombre @%s ya se usó y no se puede repetir, aunque su marcador se haya borrado. Elige otro nombre.")
	ProyectoBaseBMarcadorProtegido  = idioma.Nuevo1[string]("Marker @%s is protected and you don’t have permission to move or delete it. Ask a project administrator.", "El marcador @%s está protegido y no tienes permiso para moverlo ni borrarlo. Pídeselo a quien administra el proyecto.")
	ProyectoBaseBMarcadorYaHay      = idioma.Nuevo1[string]("There’s already a marker @%s. A moving one can be moved to another @N; for a new one choose another name.", "Ya hay un marcador @%s. Uno móvil se mueve a otro @N; para uno nuevo elige otro nombre.")
	ProyectoBaseBMarcadorEsFijo     = idioma.Nuevo1[string]("Marker @%s is fixed and doesn’t move. Create another one with a new name.", "El marcador @%s es fijo y no se mueve. Crea otro con un nombre nuevo.")
	ProyectoBaseBFaltaNMueve        = t("missing the @N to move it to", "falta el @N al que se mueve")
	ProyectoBaseBServidorNoSeBorra  = t("server markers can’t be deleted", "los marcadores del servidor no se borran")
	ProyectoBaseBAgenteNoBorra      = idioma.Nuevo1[string]("A deleted marker doesn’t come back and its name can never be used again: a person has to delete @%s. Ask them; if it’s a moving one, you can move it to another @N. Nothing was deleted.", "Un marcador borrado no vuelve y su nombre no se puede usar nunca más: @%s lo borra una persona. Pídeselo; si es móvil, puedes moverlo a otro @N. No se borró nada.")
	ProyectoBaseBMarcadorApunta     = idioma.Nuevo2[string, uint64]("“%s” already exists and points to @%d: a fixed marker is never moved or reused", "«%s» ya existe y apunta a @%d: un marcador fijo no se mueve ni se reutiliza")
	ProyectoBaseBPatronMalo         = idioma.Nuevo1[string]("“%s” isn’t a valid pattern: it starts with a letter or *, and uses lowercase letters, numbers, . _ - and * (up to 64 characters)", "«%s» no sirve como patrón: empieza con una letra o *, usa minúsculas, números, . _ - y * (hasta 64 caracteres)")
	ProyectoBaseBMaxPatrones        = idioma.Nuevo1[int]("a project allows up to %d protected patterns", "un proyecto admite hasta %d patrones protegidos")
	ProyectoBaseBNombreProtegido    = idioma.Nuevo2[string, string]("The name @%s is protected by the pattern “%s”: only a project maintainer creates, moves or deletes it, and changes the notes and attachments of its published release. With a token, it also needs project.settings.", "El nombre @%s está protegido por el patrón «%s»: solo quien mantiene el proyecto lo crea, lo mueve o lo borra, y cambia las notas y los adjuntos de su versión publicada. Con un token, además tiene que llevar project.settings.")
	ProyectoBaseBAgenteNoQuita      = idioma.Nuevo1[string]("An agent can add protected patterns or widen them, but not remove or narrow any, and this change drops “%s”: a person who maintains the project does that. Ask them, or send the list without relaxing any. Nothing changed.", "Un agente puede añadir patrones protegidos o ensancharlos, pero no quitar ni estrechar ninguno, y este cambio deja fuera «%s»: eso lo hace una persona que mantenga el proyecto. Pídeselo o envía la lista sin relajar ninguno. No se cambió nada.")
	ProyectoBaseBListaCambio        = t("The list changed while you were saving it. Read it again and retry: nothing changed.", "La lista cambió mientras la guardabas. Vuelve a leerla e inténtalo otra vez: no se cambió nada.")
	ProyectoBaseBPropositoPrincipal = t("Changes landed with jig land, plus merged proposals.", "Lo que entra con land y lo que se une de las propuestas.")
	ProyectoBaseBCupoRango          = t("the allowance per responsible person goes from 1 to 64", "el cupo por responsable va de 1 a 64")
	ProyectoBaseBPropositoLargo     = t("the purpose allows up to 300 characters", "el propósito admite hasta 300 caracteres")
	ProyectoBaseBElProyecto         = t("the project", "el proyecto")
	ProyectoBaseBNombreTronco       = t("the trunk name uses lowercase letters, numbers and . _ / - (up to 64 characters) and starts with a letter or number", "el nombre del tronco usa minúsculas, números y . _ / - (hasta 64 caracteres) y empieza con letra o número")
	ProyectoBaseBTroncoNumeros      = t("the trunk name can’t be only numbers: it would be confused with an @N", "el nombre del tronco no puede ser solo números: se confundiría con un @N")
	ProyectoBaseBPrincipalYaExiste  = t("“principal” is the trunk that already exists", "«principal» es el tronco que ya existe")
	ProyectoBaseBNaceEn             = t("“starts at” is an @N, or trunk@N (also trunk@verde): for example @50 or v1@12", "«nace en» es un @N, o tronco@N (también tronco@verde): por ejemplo @50 o v1@12")
	ProyectoBaseBNaceDesdeUno       = t("the change the trunk starts at begins at @1", "el cambio de donde nace el tronco empieza en @1")
	ProyectoBaseBPropositoTronco    = t("every trunk has a purpose (3 to 300 characters): trunks are few and have a reason to exist", "cada tronco tiene un propósito (entre 3 y 300 caracteres): los troncos son pocos y con razón de ser")
	ProyectoBaseBCupoLleno          = idioma.Nuevo2[int, int]("you already have %d open trunks (the allowance per responsible person is %d): close one first", "ya tienes %d troncos abiertos (el cupo por responsable es %d): cierra uno antes")
	ProyectoBaseBNoExisteOrigen     = idioma.Nuevo1[string]("%s, where you wanted the trunk to start, doesn’t exist. Check “Starts at” and try again.", "No existe %s, de donde querías que naciera el tronco. Revisa «Nace en» y prueba otra vez.")
	ProyectoBaseBPrincipalNoCierra  = t("“principal” can’t be closed", "«principal» no se cierra")
	ProyectoBaseBFaltaTronco        = t("missing the trunk to close", "falta el tronco que se cierra")
	ProyectoBaseBMotivoCierre       = t("the reason allows up to 200 characters", "el motivo admite hasta 200 caracteres")
	ProyectoBaseBCierraUno          = t(" Close a trunk that’s no longer used to open another.", " Cierra un tronco que ya no se use para abrir otro.")
	ProyectoBaseBMaxTroncos         = idioma.Nuevo2[int, int]("the project already has %d open trunks (the maximum is %d): close one before creating another", "el proyecto ya tiene %d troncos abiertos (el máximo es %d): cierra uno antes de crear otro")
	ProyectoBaseBTroncoCerrado      = t("The trunk is closed: it’s read-only. A closed trunk can’t be reopened; create another one from its tip.", "El tronco está cerrado: solo se puede leer. Un tronco cerrado no se reabre; crea otro desde su punta.")
	ProyectoBaseBTroncoRepetido     = t("There’s already a trunk with that name (even if it’s closed): choose another.", "Ya hay un tronco con ese nombre (aunque esté cerrado): elige otro.")
)

// twofactor
var (
	ProyectoBaseBCodigoMalo       = t("That code isn’t right: check it’s the current one from your app or an unused recovery code.", "ese código no es correcto: revisa que sea el actual de tu app o uno de recuperación sin usar")
	ProyectoBaseBSinDosPasos      = t("Two-step verification isn’t turned on for this account.", "la verificación en dos pasos no está activada en esta cuenta")
	ProyectoBaseBDosPasosYa       = t("Two-step verification is already on: turn it off before setting it up again.", "la verificación en dos pasos ya está activada: desactívala antes de configurarla de nuevo")
	ProyectoBaseBSinAlta          = t("There’s no setup in progress: start again.", "no hay un alta en curso: empieza de nuevo")
	ProyectoBaseBBloqueoApp       = idioma.Nuevo1[string]("Too many wrong app codes: you can use it again in %s. Your recovery codes, and your passkey if you have one, still work.", "demasiados códigos de la app incorrectos: podrás volver a usarla en %s. Tus códigos de recuperación, y tu passkey si tienes una, siguen sirviendo")
	ProyectoBaseBBloqueoRecuperar = idioma.Nuevo1[string]("Too many wrong recovery codes from your connection: try again in %s. Your app code, if it isn’t locked, and your passkey if you have one, still work.", "demasiados códigos de recuperación incorrectos desde tu conexión: vuelve a probar en %s. El código de tu app, si no está bloqueado, y tu passkey si tienes una, siguen sirviendo")
	ProyectoBaseBBloqueo          = idioma.Nuevo1[string]("Too many wrong codes: try again in %s.", "demasiados códigos incorrectos: vuelve a probar en %s")
	ProyectoBaseBUnicoFactor      = idioma.Nuevo1[string]("You can’t remove your only second factor: %s requires two-step verification or a passkey. Register a passkey first.", "no puedes quitar tu único segundo factor: %s exige verificación en dos pasos o una passkey. Registra una passkey antes")
)

// yamlguard
var ProyectoBaseBYamlClaves = t("yaml: a mapping has too many keys", "yaml: un diccionario tiene demasiadas claves")

// migcheck: lo que una migración puede romper de la versión anterior
var (
	ProyectoBaseBMigIncompatible          = t("declared incompatible with the previous version", "declarada incompatible con la versión anterior")
	ProyectoBaseBMigRenombraObjeto        = t("renames or moves an object the previous version uses by name", "renombra o mueve un objeto que la versión anterior usa por su nombre")
	ProyectoBaseBMigValorDeTipo           = t("adds a value to a type: the previous version may not be able to read it", "añade un valor a un tipo: la versión anterior puede no saber leerlo")
	ProyectoBaseBMigVaciaTabla            = t("empties a table", "vacía una tabla")
	ProyectoBaseBMigBloqueoExplicito      = t("takes an explicit table lock", "toma un bloqueo explícito de tabla")
	ProyectoBaseBMigReescribe             = t("rewrites the table under an exclusive lock", "reescribe la tabla con bloqueo exclusivo")
	ProyectoBaseBMigReindex               = t("REINDEX without CONCURRENTLY blocks writes", "REINDEX sin CONCURRENTLY bloquea las escrituras")
	ProyectoBaseBMigRevoke                = t("revokes permissions the previous version may need", "quita permisos que la versión anterior puede necesitar")
	ProyectoBaseBMigReescribeFilas        = idioma.Nuevo1[string]("rewrites rows of %s in a single transaction: the previous version’s writes have to wait", "reescribe filas de %s en una sola transacción: la versión anterior espera sus escrituras")
	ProyectoBaseBMigBorraFilas            = idioma.Nuevo1[string]("deletes rows of %s in a single transaction", "borra filas de %s en una sola transacción")
	ProyectoBaseBMigAisla                 = idioma.Nuevo1[string]("isolates %s by organization, a table that already existed: it adds org_id, backfills all of it and turns on the policy under an exclusive lock", "aísla por organización %s, que ya existía: añade org_id, la rellena entera y activa la política con bloqueo exclusivo")
	ProyectoBaseBMigBloqueDo              = t("DO block with schema changes that can’t be checked", "bloque DO con cambios de esquema que no se pueden comprobar")
	ProyectoBaseBMigIndiceUnico           = idioma.Nuevo1[string]("new unique index on %s: the previous version may write what is no longer allowed", "índice único nuevo en %s: la versión anterior puede escribir lo que ya no se admite")
	ProyectoBaseBMigIndiceSinConcurrently = idioma.Nuevo1[string]("index on %s without CONCURRENTLY: it blocks writes while it’s built", "índice en %s sin CONCURRENTLY: bloquea sus escrituras mientras se construye")
	ProyectoBaseBMigDisparador            = idioma.Nuevo1[string]("new trigger on %s: it changes what the previous version’s writes do", "disparador nuevo en %s: cambia lo que hacen las escrituras de la versión anterior")
	ProyectoBaseBMigPolitica              = idioma.Nuevo1[string]("new policy on %s", "política nueva en %s")
	ProyectoBaseBMigRenombraRestriccion   = idioma.Nuevo1[string]("renames a constraint of %s", "renombra una restricción de %s")
	ProyectoBaseBMigRenombraColumna       = idioma.Nuevo1[string]("renames a column or the table %s", "renombra una columna o la tabla %s")
	ProyectoBaseBMigMueveEsquema          = idioma.Nuevo1[string]("moves %s to another schema", "mueve %s a otro esquema")
	ProyectoBaseBMigQuitaUnica            = idioma.Nuevo2[string, string]("removes the unique constraint %s from %s: the previous version’s ON CONFLICT clauses stop working", "quita la restricción única %s de %s: los ON CONFLICT de la versión anterior dejan de funcionar")
	ProyectoBaseBMigQuitaRestriccion      = idioma.Nuevo2[string, string]("removes the constraint %s from %s", "quita la restricción %s de %s")
	ProyectoBaseBMigBorraColumna          = idioma.Nuevo2[string, string]("drops the column %s.%s", "borra la columna %s.%s")
	ProyectoBaseBMigCambiaTipo            = idioma.Nuevo2[string, string]("changes the type of %s.%s", "cambia el tipo de %s.%s")
	ProyectoBaseBMigPasaNotNull           = idioma.Nuevo2[string, string]("%s.%s becomes NOT NULL: the previous version may write nulls", "%s.%s pasa a NOT NULL: la versión anterior puede escribir nulos")
	ProyectoBaseBMigQuitaDefault          = idioma.Nuevo2[string, string]("removes the default of %s.%s", "quita el valor por omisión de %s.%s")
	ProyectoBaseBMigAdmiteNulos           = idioma.Nuevo2[string, string]("%s.%s allows nulls: the previous version may not be able to read them", "%s.%s admite nulos: la versión anterior puede no saber leerlos")
	ProyectoBaseBMigRestriccionNueva      = idioma.Nuevo1[string]("new constraint on %s: the previous version may write what is no longer allowed, and it’s checked with the table locked", "restricción nueva en %s: la versión anterior puede escribir lo que ya no se admite, y se comprueba con la tabla bloqueada")
	ProyectoBaseBMigGanaOrgID             = idioma.Nuevo1[string]("%s gains org_id: if the previous version treats it as global, it won’t start again", "%s gana org_id: si la versión anterior la tiene por global, no vuelve a arrancar")
	ProyectoBaseBMigNotNullSinDefault     = idioma.Nuevo2[string, string]("NOT NULL column %s.%s without DEFAULT: the previous version’s INSERTs fail", "columna %s.%s NOT NULL sin DEFAULT: los INSERT de la versión anterior fallan")
	ProyectoBaseBMigClavePrimaria         = idioma.Nuevo1[string]("new primary key on %s", "clave primaria nueva en %s")
	ProyectoBaseBMigColumnaCalculada      = idioma.Nuevo2[string, string]("column %s.%s with a value computed row by row: it rewrites the table under an exclusive lock", "columna %s.%s con valor calculado fila a fila: reescribe la tabla con bloqueo exclusivo")
	ProyectoBaseBMigColumnaUnica          = idioma.Nuevo2[string, string]("UNIQUE column %s.%s: it builds the index with the table locked", "columna %s.%s UNIQUE: construye el índice con la tabla bloqueada")
	ProyectoBaseBMigColumnaReferencia     = idioma.Nuevo2[string, string]("column %s.%s with REFERENCES: it validates the foreign key with the table locked; add the column on its own and, in a NO TRANSACTION migration, run ADD CONSTRAINT … NOT VALID and VALIDATE CONSTRAINT separately", "columna %s.%s con REFERENCES: valida la clave ajena con la tabla bloqueada; añade la columna sola y, en una migración NO TRANSACTION, ADD CONSTRAINT … NOT VALID y VALIDATE CONSTRAINT aparte")
	ProyectoBaseBMigAislaFilas            = idioma.Nuevo1[string]("turns on row-level isolation on %s, which already existed", "activa el aislamiento por filas en %s, que ya existía")
	ProyectoBaseBMigSeparaParticion       = idioma.Nuevo1[string]("detaches a partition from %s", "separa una partición de %s")
	ProyectoBaseBMigAnadeParticion        = idioma.Nuevo1[string]("attaches a partition to %s under a lock", "añade una partición a %s con bloqueo")
	ProyectoBaseBMigBorraIndiceUnico      = idioma.Nuevo1[string]("drops the unique index %s: the previous version’s ON CONFLICT clauses stop working", "borra el índice único %s: los ON CONFLICT de la versión anterior dejan de funcionar")
	ProyectoBaseBMigBorraIndice           = idioma.Nuevo1[string]("drops the index %s", "borra el índice %s")
	ProyectoBaseBMigBorraDisparador       = t("drops a trigger", "borra un disparador")
	ProyectoBaseBMigBorraTabla            = idioma.Nuevo1[string]("drops the table %s", "borra la tabla %s")
	ProyectoBaseBMigBorraVista            = idioma.Nuevo1[string]("drops the view %s", "borra la vista %s")
	ProyectoBaseBMigBorraFuncion          = idioma.Nuevo1[string]("drops the function %s", "borra la función %s")
	ProyectoBaseBMigBorraEsquema          = idioma.Nuevo1[string]("drops the schema %s", "borra el esquema %s")
	ProyectoBaseBMigBorraTipo             = idioma.Nuevo1[string]("drops the type %s", "borra el tipo %s")
	ProyectoBaseBMigBorraSecuencia        = idioma.Nuevo1[string]("drops the sequence %s", "borra la secuencia %s")
)

// histtexto: por qué paró la búsqueda en la historia
var (
	ProyectoBaseBQuedanCambios  = t("There are still earlier changes to search.", "Quedan cambios anteriores por mirar.")
	ProyectoBaseBHastaElPrimero = t("Searched back to the first change.", "Se miró hasta el primer cambio.")
)
