package textos

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"jighub/internal/idioma"
)

// Entrega: congelación, despliegues, paquetes, versiones, importar y exportar, y las tareas.
var (
	EntregaETroncoYaNoEnJig        = t("The trunk or project no longer exists in jig.", "El tronco o el proyecto ya no existe en jig.")
	EntregaEJigNoAcepto            = idioma.Nuevo1[string]("jig didn’t accept it: %s", "jig no la aceptó: %s")
	EntregaEOrgSoloDueno           = t("Only an owner adds and removes an organization-wide freeze: signed in on the web, or with a token of theirs that has org.freeze checked and isn’t limited to projects.", "La congelación de toda la organización la pone y la quita un dueño: con su sesión en la web, o con un token suyo que lleve org.freeze marcado y sin recortar a proyectos.")
	EntregaEExcepcionNoMiembro     = idioma.Nuevo1[string]("@%s can’t be an exception: it has to be a person in the organization.", "@%s no puede quedar como excepción: tiene que ser una persona de la organización.")
	EntregaEOrgEnteroOPrincipal    = t("Across the organization, each project is frozen either whole or only its main trunk.", "En toda la organización se congela cada proyecto entero o solo su tronco principal.")
	EntregaEOrgMaximo              = idioma.Nuevo1[int]("The organization already has %d unfinished freezes, which is the maximum. Remove one.", "La organización ya tiene %d congelaciones sin acabar, que son el máximo. Quita alguna.")
	EntregaEOrgSinProyectos        = t("The organization has no project to freeze.", "La organización no tiene ningún proyecto que congelar.")
	EntregaEOrgYaNoEsta            = t("That freeze doesn’t exist, already ended or was already removed.", "Esa congelación no existe, ya acabó o ya la quitaron.")
	EntregaEPaseLoPide             = t("A pass is requested by a person who can land changes in this project; their agents can’t use it.", "Un pase lo pide una persona que pueda meter cambios en este proyecto; a sus agentes no les vale.")
	EntregaEPaseNoServiria         = t("A pass wouldn’t let anything in here: jig doesn’t tell people apart over its local socket. To let something in you have to remove the window.", "Aquí un pase no dejaría entrar nada: jig no distingue a las personas por su socket local. Para dejar entrar algo hay que quitar la ventana.")
	EntregaEVentanaNoExiste        = t("That window doesn’t exist, already ended or was removed.", "Esa ventana no existe, ya acabó o la quitaron.")
	EntregaENoNecesitasPedirlo     = t("You don’t need to ask: you’re one of those who can open their own pass, on the Freeze window page.", "No necesitas pedirlo: estás entre quienes abren su pase, en la página Congelación.")
	EntregaEYaLoPediste            = t("You already asked: wait for the decision.", "Ya lo pediste: espera a que lo decidan.")
	EntregaEPaseNoServiriaCorto    = t("A pass wouldn’t let anything in here: to let something in you have to remove the window.", "Aquí un pase no dejaría entrar nada: para dejar entrar algo hay que quitar la ventana.")
	EntregaEPeticionYaNoEsta       = t("That request is gone: it was decided or the window ended.", "Esa petición ya no está: la decidieron o la ventana acabó.")
	EntregaEPaseDeOrg              = t("That freeze is organization-wide: an owner of the organization approves the pass.", "Esa congelación es de toda la organización: el pase lo aprueba un dueño de la organización.")
	EntregaETuPropioPase           = t("Someone else approves your own pass.", "Tu propio pase lo aprueba otra persona.")
	EntregaEVentanaNoEmpezo        = t("The window hasn’t started yet: approve the pass when it’s about to apply.", "La ventana todavía no empezó: aprueba el pase cuando vaya a regir.")
	EntregaENoTeTocaDecidir        = t("There’s no such request, or it isn’t yours to decide.", "No hay esa petición, o no te toca decidirla.")
	EntregaEEscribeParaQue         = idioma.Nuevo1[int]("Write what you need the pass for (up to %d characters).", "Escribe para qué necesitas el pase (hasta %d caracteres).")
	EntregaEDemasiadosPases        = idioma.Nuevo1[int]("There are %d pass requests waiting for a decision, which is the maximum.", "Hay %d peticiones de pase sin decidir, que son el máximo.")
	EntregaEYaNoPuedeMeter         = idioma.Nuevo1[string]("@%s can no longer land changes in this project.", "@%s ya no puede meter cambios en este proyecto.")
	EntregaEDecideEnWeb            = t("A requested pass is decided on the web by a person who manages the project.", "Un pase pedido lo decide en la web una persona que administra el proyecto.")
	EntregaETienesPase             = t("You have a pass", "Tienes un pase")
	EntregaEValeHasta              = idioma.Nuevo1[string]("It’s valid until %s for whatever you do with your account.", "Vale hasta el %s para lo que hagas con tu cuenta.")
	EntregaENoTeDieronPase         = t("You didn’t get the pass", "No te dieron el pase")
	EntregaESigueParaTi            = t("The freeze still applies to you. Talk to whoever manages the project if it can’t wait.", "La congelación sigue para ti. Habla con quien administra el proyecto si no puede esperar.")
	EntregaEPidePase               = idioma.Nuevo1[string]("@%s asks for a pass through a freeze", "@%s pide un pase para una congelación")
	EntregaEMotivoDecide           = idioma.Nuevo1[string]("Reason: %s. It’s decided on the Freeze window page.", "Motivo: %s. Se decide en la página Congelación.")
	EntregaETituloEn               = idioma.Nuevo2[string, string]("%s in %s", "%s en %s")
	EntregaELoEntro                = idioma.Nuevo2[string, string]("%s landed it on %s.", "Lo entró %s el %s.")
	EntregaEDuraHasta              = idioma.Nuevo2[string, string](" The window lasts until %s. Reason: %s.", " La ventana dura hasta el %s. Motivo: %s.")
	EntregaEEntroEnTronco          = idioma.Nuevo2[string, string]("@%s landed in %s during a freeze", "@%s entró en %s durante una congelación")
	EntregaEEntroDurante           = idioma.Nuevo1[string]("@%s landed during a freeze", "@%s entró durante una congelación")
	EntregaESaltarEnWeb            = t("A person skips the wait on the jighub web, with their session: not with a token, not even a personal one.", "La espera la salta una persona en la web de jighub, con su sesión: con un token no, tampoco con el personal.")
	EntregaEEstaBloqueado          = idioma.Nuevo2[string, string]("%s is locked (%s)", "%s está bloqueado (%s)")
	EntregaENoPuedeEmpezar         = idioma.Nuevo1[string]("It can’t start yet: %s.", "Todavía no puede empezar: %s.")
	EntregaEEsperaProgramada       = idioma.Nuevo1[string]("there’s a wait scheduled until %s", "hay una espera programada hasta el %s")
	EntregaECongeladoHasta         = idioma.Nuevo2[string, string]("the project is frozen until %s (%s)", "el proyecto está congelado hasta el %s (%s)")
	EntregaEFueraDeVentana         = idioma.Nuevo1[string]("outside the deployment window (%s)", "fuera de la ventana de despliegue (%s)")
	EntregaEOtroEnCurso            = idioma.Nuevo1[int64]("another deployment is running, the one for @%d", "hay otro despliegue en curso, el de @%d")
	EntregaEPodra                  = idioma.Nuevo1[string](" It can on %s.", " Podrá el %s.")
	EntregaESaltarPidePermiso      = t("Skipping the wait takes permission to change the project’s settings.", "Saltar la espera pide permiso para ajustar el proyecto.")
	EntregaEPorQueNoPuedeEsperar   = t("Write why it can’t wait.", "Escribe por qué no puede esperar.")
	EntregaEMotivoMax              = idioma.Nuevo1[int]("The reason can be at most %d characters.", "El motivo admite %d caracteres como mucho.")
	EntregaEEntornoYaNo            = t("That environment is gone.", "Ese entorno ya no está.")
	EntregaEBloqueoNoSeSalta       = idioma.Nuevo1[string]("%s is locked and a lock can’t be skipped: it has to be removed.", "%s está bloqueado y el bloqueo no se salta: hay que quitarlo.")
	EntregaENoEstaEsperando        = t("This deployment isn’t waiting.", "Este despliegue no está esperando.")
	EntregaEYaNoEspera             = t("This deployment is no longer waiting.", "Este despliegue ya no está esperando.")
	EntregaEIncidenteAgente        = idioma.Nuevo2[string, string]("%s (agent %s)", "%s (agente %s)")
	EntregaEIncidenteTomado        = idioma.Nuevo2[string, string]("%s already has that incident. You can take over if they give no sign until %s UTC.", "Ese incidente ya lo tiene %s. Se puede relevar si no da señales hasta las %s UTC.")
	EntregaENadiePrueba            = t("Nobody tests this project’s changes yet.", "Nadie prueba los cambios de este proyecto todavía.")
	EntregaEProbaraAlConectar      = t("It will be tested when the machine that tests this project connects.", "Se probará cuando se conecte la máquina que prueba este proyecto.")
	EntregaEQueEsVerde             = t("“Green” is the latest change on the trunk that passed the tests.", "«Verde» es el último cambio del tronco que pasó las pruebas.")
	EntregaESinMaquinas            = t("Untested: test machines can’t be connected here yet. “Green” is the latest change on the trunk that passed the tests.", "Sin probar: aquí todavía no se pueden conectar máquinas de pruebas. «Verde» es el último cambio del tronco que pasó las pruebas.")
	EntregaESinMaquinasSiSeUne     = t("Test machines can’t be connected here yet: if it’s merged, it stays untested. “Green” is the latest change on the trunk that passed the tests.", "Aquí todavía no se pueden conectar máquinas de pruebas: si se une, queda sin probar. «Verde» es el último cambio del tronco que pasó las pruebas.")
	EntregaEExigeRevision          = t("This project requires review: only a proposal merged by someone else gets into the trunk. Nothing changed; push the change as a proposal.", "Este proyecto exige revisión: al tronco solo entra una propuesta que une otra persona. No cambió nada; sube el cambio como propuesta.")
	EntregaEExigeRevisionReversion = idioma.Nuevo1[uint64]("This project requires review and @%d is a revert: reverting it puts code back into the trunk. Nothing changed; do it with a proposal.", "Este proyecto exige revisión y @%d es una reversión: revertirla vuelve a meter código en el tronco. No cambió nada; ponlo con una propuesta.")
	EntregaESeCorto                = t("The connection to the project dropped and we don’t know whether it was done. Check before trying again.", "Se cortó la conexión con el proyecto y no sabemos si llegó a hacerse. Compruébalo antes de repetirlo.")
	EntregaENoResponde             = t("The project isn’t responding right now. Try again in a few minutes.", "El proyecto no responde ahora mismo. Prueba otra vez en unos minutos.")
	EntregaEDemasiadas             = t("There are too many requests at once and it couldn’t be completed. Wait a moment and try again.", "Hay demasiadas peticiones a la vez y no se pudo completar. Espera un momento y prueba otra vez.")
	EntregaESinPermiso             = t("You don’t have permission to do this in this project. Ask whoever manages it.", "No tienes permiso para hacer esto en este proyecto. Pídeselo a quien lo administra.")
	EntregaEConflicto              = t("Another change landed first and they can’t be merged automatically. Open it again and redo your change.", "Otro cambio entró antes y no se pueden unir solos. Vuelve a abrirlo y repite tu cambio.")
	EntregaEBorrado                = t("Nothing landed: the change removes almost everything in a file that already existed. Check that you really want to replace it.", "No entró nada: el cambio quita casi todo lo que había en un archivo que ya existía. Revisa que de verdad quieres reemplazarlo.")
	EntregaEComprobacion           = t("The project’s check failed with this change, so it didn’t land. This is what it said: ", "La comprobación del proyecto falló con este cambio, así que no entró. Esto es lo que dijo: ")
	EntregaEOcupado                = t("The project is busy with other changes. Wait a few seconds and try again.", "El proyecto está ocupado con otros cambios. Espera unos segundos y prueba otra vez.")
	EntregaEScan                   = t("Nothing landed: the [scan] rules in jig.toml stop it.", "No entró nada: lo frenan las reglas [scan] de jig.toml.")
	EntregaEArchivoClaves          = t("Nothing landed: jig doesn’t store key or password files (.env, private keys, certificates, .npmrc and the like). Remove it or use another name; an example without values can be called .env.example.", "No entró nada: jig no deja guardar archivos de claves o contraseñas (.env, claves privadas, certificados, .npmrc y parecidos). Quítalo o usa otro nombre; un ejemplo sin valores puede llamarse .env.example.")
	EntregaENombreNoVale           = t("That file or folder name can’t be used in this project. Choose another.", "Ese nombre de archivo o carpeta no se puede usar en este proyecto. Elige otro.")
	EntregaETomlNoVale             = t("Nothing landed: the change to jig.toml isn’t accepted: ", "No entró nada: el cambio a jig.toml no se acepta: ")
	EntregaEDatosNoAceptados       = t("The project didn’t accept that data. Check it and try again.", "El proyecto no aceptó esos datos. Revísalos y prueba otra vez.")
	EntregaEYaNoEsta               = t("That is no longer in the project. Reload the page.", "Eso ya no está en el proyecto. Recarga la página.")
	EntregaECerrado                = t("This is already closed and takes no more changes.", "Esto ya está cerrado y no admite más cambios.")
	EntregaETopePropuestas         = t("The project already has too many open proposals at once. Close or merge one and try again.", "El proyecto ya tiene demasiadas propuestas abiertas a la vez. Cierra o une alguna y prueba otra vez.")
	EntregaEColaLlena              = t("The task queue is full. Try again later.", "La cola de tareas está llena. Prueba otra vez más tarde.")
	EntregaESinEspacio             = t("There’s no space left in the project. Delete what you don’t use or ask whoever manages this installation for more.", "No queda espacio en el proyecto. Borra lo que no uses o pide más a quien administra esta instalación.")
	EntregaETodaviaNo              = t("This installation can’t do this yet. Tell whoever manages it.", "Esta instalación todavía no puede hacer esto. Avisa a quien la administra.")
	EntregaEAlgoFallo              = t("Something failed and nothing was done. Try again; if it happens again, tell whoever manages this installation.", "Algo falló y no se hizo nada. Prueba otra vez; si se repite, avisa a quien administra esta instalación.")
	EntregaEDanado                 = t("The server found something damaged or missing in what it has stored of this project and did nothing. Trying again won’t fix it: tell whoever manages this installation, so they can recover it from a backup.", "El servidor encontró que algo de lo que guarda de este proyecto está dañado o falta, y no hizo nada. Repetirlo no lo arregla: avisa a quien administra esta instalación para que lo recupere de un respaldo.")
	EntregaETopeProyectos          = t("This installation reached the maximum number of projects it allows: none can be created, imported or forked right now. It isn’t because of your account. Tell whoever manages it.", "La instalación llegó al máximo de proyectos que admite: ahora no se puede crear, importar ni derivar ninguno. No es por tu cuenta. Avisa a quien la administra.")
	EntregaESinDireccionAdmin      = t("The jig address for the network is missing: set JIGHUB_JIGD_PUBLIC_URL with its https address, no path (in compose, JIGD_PUBLIC_URL in .env).", "Falta la dirección de jig para la red: pon el ajuste JIGHUB_JIGD_PUBLIC_URL con su https, sin ruta (en compose, JIGD_PUBLIC_URL del .env).")
	EntregaESinDireccionMiembro    = t("The jig address for the network is missing: ask whoever manages the installation for it.", "Falta la dirección de jig para la red: pídesela a quien administra la instalación.")
	EntregaEDesdeTuMaquina         = t("From your computer", "Desde tu máquina")
	EntregaEJigEsElPrograma        = t("is the program for working from your computer: what you land with it reaches the trunk, the project’s history.", "es el programa para trabajar desde tu equipo: lo que entras con él llega al tronco, la historia del proyecto.")
	EntregaEOrdenCopiada           = t("Command copied", "Orden copiada")
	EntregaECopiarOrdenJh          = t("Copy jh command", "Copiar orden jh")
	EntregaEExportSoloDueno        = t("Only the owner can export the whole project.", "Exportar el proyecto entero solo puede hacerlo su dueño.")
	EntregaEExportEnMarcha         = t("This project already has an export being prepared. Wait for it to finish.", "Ya hay una exportación de este proyecto en preparación. Espera a que termine.")
	EntregaEExportNoHay            = t("You have no export with that identifier.", "No hay ninguna exportación tuya con ese identificador.")
	EntregaEExportNoDisponible     = t("That file isn’t available: it didn’t finish, failed or expired. Request another export.", "Ese archivo no está disponible: no terminó, falló o caducó. Pide otra exportación.")
	EntregaEExportPerdioAcceso     = t("The file names a project you can no longer read. Request another export.", "El archivo nombra un proyecto que ya no puedes leer. Pide otra exportación.")
	EntregaENoHayVersion           = idioma.Nuevo1[string]("There’s no published release “%s”.", "No hay una versión publicada «%s».")
	EntregaENoEsAnterior           = idioma.Nuevo3[string, string, string]("“%s” points to %s: it isn’t before %s.", "«%s» apunta a %s: no es anterior a %s.")
	EntregaEYaPublicada            = idioma.Nuevo1[string]("“%s” is already published.", "«%s» ya está publicada.")
	EntregaEHoraPasada             = t("That time has passed: set a future one (times are UTC).", "Esa hora ya pasó: pon una futura (las horas son UTC).")
	EntregaEUnAnoMaximo            = t("A release can be scheduled at most one year ahead.", "Se programa como mucho con un año de antelación.")
	EntregaESinProgramar           = idioma.Nuevo1[string]("“%s” has no scheduled publication.", "«%s» no tiene una publicación programada.")
	EntregaETareaSinMaquina        = t("This project has no machine registered: what runs on its own isn’t started. Whoever manages it registers one with “jig runner login” and starts it with “jig runner --tasks” (today, also --tasks-unconfined).", "El proyecto no tiene ninguna máquina registrada: lo que corre solo no se lanza. Quien lo administra registra una con «jig runner login» y la arranca con «jig runner --tasks» (hoy, también --tasks-unconfined).")
	EntregaEPidioCancelar          = t("Cancellation was requested: it leaves the queue as soon as jig confirms it.", "Se pidió cancelarla: sale de la cola en cuanto jig lo confirme.")
	EntregaEProyectoArchivado      = t("The project is archived.", "El proyecto está archivado.")
	EntregaEProyectoSinEnlace      = t("The project isn’t linked to jig right now: nothing runs until that’s sorted out.", "El proyecto no está enlazado con jig ahora mismo: hasta que se aclare no sale nada.")
	EntregaEEsperaQueSalga         = idioma.Nuevo2[int64, string]("Waiting for this to succeed at @%d: %s.", "Espera que salga bien en @%d: %s.")
	EntregaEEsperaTurno            = idioma.Nuevo3[string, string, int64]("Waiting its turn in group “%s”: a run of “%s” on @%d goes first.", "Espera su turno en el grupo «%s»: va delante una ejecución de «%s» sobre @%d.")
	EntregaEEsperaAutomatica       = idioma.Nuevo2[string, int64]("Waiting for the running automatic run of “%s”, on @%d, to finish.", "Espera a que termine la ejecución automática de «%s» que está en marcha, sobre @%d.")
	EntregaETodaviaNoEnCola        = t("It isn’t in jig’s queue yet: it goes as soon as it can (if the queue is full it’s tried again).", "Todavía no está en la cola de jig: sale en cuanto pueda (si la cola está llena se vuelve a intentar).")
	EntregaENadieConPermiso        = t("No machine of this project can run it now: whoever registered them no longer manages it. It expires in 24 hours.", "Ninguna máquina del proyecto puede correrlo ahora: quien las registró ya no lo administra. Caduca a las 24 horas.")
	EntregaESinNingunaMaquina      = idioma.Nuevo1[string]("The project has no machine: whoever manages it registers one and %s. It expires in 24 hours.", "El proyecto no tiene ninguna máquina: quien lo administra registra una y %s. Caduca a las 24 horas.")
	EntregaESinSenales             = idioma.Nuevo1[string]("No machine of this project is connected or has checked in yet: %s. It expires in 24 hours.", "Ninguna máquina del proyecto está conectada ni ha dado señales todavía: %s. Caduca a las 24 horas.")
	EntregaEUltimaSenal            = idioma.Nuevo2[string, string]("No machine of this project is connected. The last signal came from “%s”, on %s UTC. It expires in 24 hours.", "Ninguna máquina del proyecto está conectada. La última señal fue de «%s», el %s UTC. Caduca a las 24 horas.")
	EntregaESinEtiquetas           = t("Some machines checked in recently, but jig didn’t give their labels or whether they’re busy. It expires in 24 hours.", "Hay máquinas con señales recientes, pero jig no dijo sus etiquetas ni si están ocupadas. Caduca a las 24 horas.")
	EntregaEMaquinaTomaTareas      = idioma.Nuevo1[string](" A machine takes tasks if it %s.", " Una máquina toma tareas si %s.")
	EntregaENadieAnuncia           = idioma.Nuevo3[string, string, string]("No connected machine announces everything it asks for (%s). Missing: %s.%s It expires in 24 hours.", "Ninguna máquina conectada anuncia todo lo que pide (%s). Falta: %s.%s Caduca a las 24 horas.")
	EntregaEHayUnaLibre            = t("A free machine can take it: it goes in a few seconds. jig hands out change tests first.", "Hay una máquina libre que puede tomarla: sale en unos segundos. jig da antes las pruebas de los cambios.")
	EntregaEMaquinasOcupadas       = t("The connected machines that can run it are busy. It expires in 24 hours.", "Las máquinas conectadas que pueden correrla están ocupadas. Caduca a las 24 horas.")
	EntregaEMaquinasCastigadas     = t("jig isn’t giving work for a while to the machines that can run it: they ran over time on the last one. It expires in 24 hours.", "jig no da trabajo un rato a las máquinas que pueden correrla: se pasaron de tiempo en el anterior. Caduca a las 24 horas.")
	EntregaESeArrancaCon           = idioma.Nuevo1[string]("is started with jig runner %s", "se arranca con jig runner %s")
	EntregaEOpcionesSecretos       = t("--tasks --secrets (today, also --tasks-unconfined), and whoever manages it authorizes it for secrets", "--tasks --secrets (hoy, también --tasks-unconfined) y quien administra la autoriza para secretos")
	EntregaEOpcionesTareas         = t("--tasks (today, also --tasks-unconfined)", "--tasks (hoy, también --tasks-unconfined)")
	EntregaERetencion              = idioma.Nuevo2[int, int]("Runs are kept from 1 to %d days and their files from 1 to %d, no longer than the run itself", "las ejecuciones se guardan de 1 a %d días y sus archivos de 1 a %d, sin pasar de lo que dura la ejecución")
	EntregaEPkgAyudaPackageJSON    = t("# in package.json: ", "# en package.json: ")
	EntregaEPkgAyudaCargoToml      = t("# in Cargo.toml: ", "# en Cargo.toml: ")
	EntregaEPkgAyudaNombreCrate    = t(" (or name the crate ", " (o que el crate se llame ")
	EntregaEPkgAyudaPyproject      = t("# in pyproject.toml: ", "# en pyproject.toml: ")
	EntregaEPkgAyudaTwine          = t("# or with twine: ", "# o con twine: ")
	EntregaEPkgAyudaUv             = t("# if it depends on packages from pypi.org, with uv (each name comes only from the first index that has it):", "# si depende de paquetes de pypi.org, con uv (cada nombre sale solo del primer índice que lo tiene):")
	EntregaEPkgAyudaPip            = t("# --index-url, never --extra-index-url: with two indexes pip takes the highest version from either one, and someone can\n# publish a package with your name on pypi.org.", "# --index-url, nunca --extra-index-url: con dos índices pip toma la versión más alta de cualquiera y alguien puede\n# publicar en pypi.org un paquete con tu nombre.")
	EntregaEPkgAyudaNombre         = t("NAME", "NOMBRE")
	EntregaEPkgAyudaArchivo        = t("FILE", "ARCHIVO")
	EntregaEPkgFormatoArchivos     = t("files", "archivos")
	EntregaEPkgFormatoContenedores = t("containers", "contenedores")
	EntregaEPkgNoExiste            = t("That package doesn’t exist.", "No existe ese paquete.")
	EntregaEPkgCerrado             = t("The installation administrators closed this project: its packages aren’t served or accepted.", "La administración de la instalación cerró este proyecto: sus paquetes no se sirven ni se aceptan.")
	EntregaEPkgNombreOcupado       = t("That name isn’t available in this organization. Choose another one.", "Ese nombre no está disponible en esta organización. Elige otro.")
	EntregaEPkgCambio              = t("The package changed in the meantime: try again.", "El paquete cambió entretanto: vuelve a intentarlo.")
	EntregaEPkgSinDisco            = t("The file isn’t on jighub’s disk.", "El archivo no está en el disco de jighub.")
	EntregaEPkgConservar           = idioma.Nuevo1[int]("The number to keep goes from 1 to %d; 0 keeps them all.", "Cuántas conservar va de 1 a %d; 0 las conserva todas.")
	EntregaEPkgNoPublica           = t("Your token or role doesn’t allow publishing packages in this project (package.publish scope). Use a token with “Publish and retract packages” (in CI, a policy with that permission); if you don’t have one, ask whoever maintains the project.", "El token o tu rol no permiten publicar paquetes en este proyecto (alcance package.publish). Usa un token con «Publicar y retirar paquetes» (en CI, una política con ese permiso); si no lo tienes, pídeselo a quien mantiene el proyecto.")
	EntregaEPkgDecideDueno         = t("An owner has to decide on the web first which project this is.", "Un dueño tiene que decidir primero en la web qué proyecto es.")
	EntregaEPkgArchivado           = t("An archived project is read-only. Its owner reopens it, in Settings → Storage & delete → Archive, transfer or delete.", "Un proyecto archivado es de solo lectura. Lo reabre quien es dueño, en Ajustes → Espacio y borrado → Archivar, traspasar o borrar.")
	EntregaEPkgLimitado            = t("Whoever maintains this project limited your participation.", "Quien mantiene este proyecto limitó tu participación.")
	EntregaEPkgRetiraMantiene      = t("Retracting a version is up to whoever maintains the project.", "Retirar una versión es de quien mantiene el proyecto.")
	EntregaEAudInsigniaPublicada   = t("Published a badge", "Publicó una insignia")
	EntregaEAudInsigniaRetirada    = t("Withdrew a published badge", "Retiró una insignia publicada")
	EntregaEAudClaveInsignias      = t("Created the badge key", "Creó la clave de insignias")
	EntregaEAudClaveAnulada        = t("Revoked the badge key", "Anuló la clave de insignias")
	EntregaEEstiloDesconocido      = t("Unknown style: use plano or plano-cuadrado", "estilo desconocido: usa plano o plano-cuadrado")
	EntregaEInsCobertura           = t("coverage", "cobertura")
	EntregaEInsPropuestas          = t("proposals", "propuestas")
	EntregaEInsNingunaAbierta      = t("none open", "ninguna abierta")
	EntregaEInsAbiertas            = idioma.NuevoPlural("%s open", "%s open", "%s abierta", "%s abiertas")
	EntregaEInsTituloCobertura     = t("Coverage", "Cobertura")
	EntregaEInsTituloAbiertas      = t("Open proposals", "Propuestas abiertas")
	EntregaEInsTituloTronco        = t("Trunk status", "Estado del tronco")
	EntregaENoSeCambio             = t("Nothing changed", "No se cambió")
	EntregaEYaNoHabiaClave         = t("There was no key anymore.", "Ya no había clave.")
	EntregaENoSeGuardo             = t("It wasn’t saved", "No se guardó")
	EntregaEFalloNuestro           = t("It’s our fault; try again.", "Es un fallo nuestro; inténtalo de nuevo.")
	EntregaEInsRetirada            = t("Badge withdrawn: it’s no longer served.", "Insignia retirada: ya no se sirve.")
	EntregaEInsPublicadaOk         = t("Badge published.", "Insignia publicada.")
	EntregaEClaveAnulada           = t("Key revoked.", "Clave anulada.")
	EntregaEClaveDeInsignias       = t("Badge key", "Clave de insignias")
	EntregaEPermisoWebhooks        = t("organization webhooks", "webhooks de organización")
	EntregaEDiffNoVisto            = t("This browser hasn’t shown the proposal’s diff yet. Look at its changes in “Files” and press again.", "En este navegador todavía no se ha mostrado el diff de la propuesta. Mira sus cambios en «Archivos» y vuelve a pulsar.")
	EntregaEVersionNoValida        = t("Invalid version.", "Versión no válida.")
	EntregaEBorradorSinDiscusion   = t("A draft has no discussion: publish the release first.", "Un borrador no tiene discusión: publica la versión primero.")
	EntregaEEsFalloNuestro         = t("it’s our fault", "es un fallo nuestro")
	EntregaEDiscusionNoSeAbrio     = idioma.Nuevo1[string]("The release was published, but the discussion wasn’t opened: %s. You can open it from here.", "La versión se publicó, pero la discusión no se abrió: %s. Puedes abrirla desde aquí.")
	EntregaEDiscusionLaAbre        = t("A release’s discussion is opened by whoever maintains the project", "La discusión de una versión la abre quien mantiene el proyecto")
	EntregaEAgentesNo              = t("Agents don’t open it.", "Los agentes no la abren.")
	EntregaEDiscusionAbierta       = t("Discussion opened in announcements. You can complete its text.", "Discusión abierta en los anuncios. Puedes completar su texto.")
	EntregaEProgramadaOk           = t("Scheduled: it publishes by itself at that time if by then you can still publish it.", "Quedó programada: se publica sola a esa hora si para entonces todavía puedes publicarla.")
	EntregaEDesprogramadaOk        = t("The scheduled publication was canceled.", "Se canceló la publicación programada.")
	EntregaEAudProgramo            = t("Scheduled a release’s publication", "Programó la publicación de una versión")
	EntregaEAudCancelo             = t("Canceled a release’s scheduled publication", "Canceló la publicación programada de una versión")
	EntregaEPonFecha               = t("Enter the date and time it publishes (UTC).", "Pon la fecha y la hora en que se publica (UTC).")
	EntregaESesionNoLeida          = t("We couldn’t read your session. It wasn’t scheduled: try again.", "No pudimos leer tu sesión. No quedó programada: prueba otra vez.")
	EntregaEProgramacionNoGuardada = t("We couldn’t save the scheduled publication.", "No pudimos guardar la publicación programada.")
	EntregaESinArchivos            = idioma.Nuevo1[string]("%s published, but without its files", "Publicada %s, pero sin sus archivos")
	EntregaEArchivosNo             = t("The files couldn’t be prepared. Request them from the release page.", "No se pudieron preparar los archivos. Pídelos desde la página de la versión.")
	EntregaEHitoAbierto            = idioma.Nuevo1[string]("%s published, but its milestone is still open", "Publicada %s, pero su hito sigue abierto")
	EntregaEHitoNoCerrado          = t("The milestone couldn’t be closed on publishing. Close it from Milestones.", "No se pudo cerrar el hito al publicar. Ciérralo desde Hitos.")
	EntregaENoSePublico            = idioma.Nuevo1[string]("Release %s wasn’t published", "No se publicó la versión %s")
	EntregaEPruebas                = t("Tests", "Pruebas")
	EntregaEPruebasInestables      = t("Flaky tests", "Pruebas inestables")
	EntregaENingunaInestable       = t("No test has both passed and failed on the same content.", "Ninguna prueba ha pasado y fallado sobre el mismo contenido.")
	EntregaEPasaronYFallaron       = t("They passed and failed on the same change or the same proposal version.", "Pasaron y fallaron sobre el mismo cambio o la misma versión de propuesta.")
	EntregaEPrueba                 = t("Test", "Prueba")
	EntregaECategoria              = t("Category", "Categoría")
	EntregaEVeces                  = t("Times", "Veces")
	EntregaEUltimoCambio           = t("Latest change", "Último cambio")
	EntregaEEnUnaPropuesta         = t("in a proposal", "en una propuesta")
	EntregaEPruebasLentas          = t("Slowest tests", "Pruebas más lentas")
	EntregaEDelCambio              = t("From change", "Del cambio")
	EntregaEUltimoConResultados    = t(", the latest one with results.", ", el último con resultados.")
	EntregaETiempo                 = t("Time", "Tiempo")
	EntregaEYaInestable            = t("has been flaky before", "ya ha sido inestable")
	EntregaEPorApiOTerminal        = t(": see them through the API or the terminal.", ": míralas por la API o la terminal.")
	EntregaEPorElTope              = t("Because of the limit, from one upload", "Por el tope, de un envío")
	EntregaEPillFalla              = t("Failed", "Falla")
	EntregaEPillInestable          = t("Flaky", "Inestable")
	EntregaEPruebasDeVersion       = idioma.Nuevo1[string]("Tests of version %s", "Pruebas de la versión %s")
	EntregaECuentaPruebas          = idioma.NuevoPlural("%s test", "%s tests", "%s prueba", "%s pruebas")
	EntregaECuentaPasan            = idioma.NuevoPlural("%s passes", "%s pass", "%s pasa", "%s pasan")
	EntregaECuentaFallan           = idioma.NuevoPlural("%s fails", "%s fail", "%s falla", "%s fallan")
	EntregaECuentaInestables       = idioma.NuevoPlural("%s flaky", "%s flaky", "%s inestable", "%s inestables")
	EntregaECuentaSaltadas         = idioma.NuevoPlural("%s skipped", "%s skipped", "%s saltada", "%s saltadas")
	EntregaECuentaMas              = idioma.NuevoPlural("%s more test isn’t shown", "%s more tests aren’t shown", "%s prueba más no sale", "%s pruebas más no salen")
	EntregaECuentaNoGuardadas      = idioma.NuevoPlural("%s test wasn’t saved", "%s tests weren’t saved", "%s prueba no se guardó", "%s pruebas no se guardaron")
	EntregaEConectarMaquina        = t("Connect a machine", "Conectar una máquina")
	EntregaETroncoEs               = t("The trunk is the project’s history: each change lands with a number", "El tronco es la historia del proyecto: cada cambio entra con un número")
	EntregaEVerdeEs                = t(" “Green” is the latest one that passed the tests.", " «Verde» es el último que pasó las pruebas.")
	EntregaEYDespuesSePrueba       = t(" and is tested afterwards.", " y después se prueba.")
	EntregaEYSePruebaAPedido       = t(" and is tested when someone asks.", " y se prueba cuando alguien lo pide.")
	EntregaESinRunner              = t("Untested, no runner is connected.", "Sin probar, no hay ningún runner conectado.")
	EntregaESinVerificacion        = t("Untested: the project doesn’t have verification turned on in its jig.toml.", "Sin probar: el proyecto no tiene la verificación encendida en su jig.toml.")
	EntregaEPqSinMaquinas          = t(": test machines can’t be connected here yet", ": aquí todavía no se pueden conectar máquinas de pruebas")
	EntregaEPqSinRunner            = t(", no runner is connected", ", no hay ningún runner conectado")
	EntregaEPqServidorNo           = t(": the server doesn’t run tests on them yet", ": el servidor todavía no corre las pruebas sobre ellos")
	EntregaEPqAPedido              = t(": they’re tested when someone asks", ": se prueban cuando alguien lo pide")
	EntregaEPqApagada              = t(": the project’s verification is off", ": la verificación del proyecto está apagada")
	EntregaEPqAlConectar           = t(": they’ll be tested when the machine connects", ": se probarán cuando se conecte la máquina")
	EntregaERegistroCorrida        = t("Log of the run that failed", "Registro de la corrida que falló")
	EntregaEUltimoDeLaCorrida      = idioma.Nuevo2[string, string]("The last output of run %s, on %s, which finished", "Lo último que imprimió la corrida %s, sobre %s, que terminó")
	EntregaEFaltaPrincipio         = t("The beginning is missing.", "Falta el principio.")
	EntregaESoloMiembros           = t("Only project members see it.", "Solo lo ven los miembros del proyecto.")
	EntregaEDiscusionNumero        = idioma.Nuevo1[string]("Discussion #%s", "Discusión #%s")
	EntregaEOculta                 = t("hidden", "oculta")
	EntregaEAbrirDiscusion         = t("Open a discussion for this release", "Abrir discusión de esta versión")
	EntregaEAbrirAlPublicar        = t("Open a discussion for this release when publishing it (in announcements)", "Abrir discusión de esta versión al publicarla (en los anuncios)")
	EntregaEAnunciaVersion         = t("Announces a release", "Anuncia una versión")
	EntregaEVersionEtiqueta        = idioma.Nuevo1[string]("Release %s", "Versión %s")
	EntregaEEnNingunaVersion       = t("In no release", "En ninguna versión")
	EntregaETodaviaEnNinguna       = t("Not in any release yet", "Todavía en ninguna versión")
	EntregaEDesde                  = t("Since", "Desde")
	EntregaEEstableDesde           = t("stable since", "estable desde")
	EntregaEPreliminar             = t("prerelease", "preliminar")
)

// ---------- migrar, exportar y enviar a git: lo que queda guardado en la base ----------

// entregaEGuardables son los textos que se guardan en español y se traducen al pintarlos; %s y %d son lo que
// cambia. El primero que encaja gana.
var entregaEGuardables = []idioma.Texto{
	t("Migration canceled.", "Migración cancelada."),
	t("We couldn’t check your permission. Resume it in a moment.", "No se pudo comprobar tu permiso. Reanúdala en un momento."),
	t("We couldn’t check your permission.", "No se pudo comprobar tu permiso."),
	t("The migration ran past its time limit. What was brought so far is already in the project.", "La migración pasó de su plazo. Lo traído hasta aquí ya está en el proyecto."),
	plantilla("Unexpected failure: %s", "Fallo inesperado: %s"),
	plantilla("An attempt failed: %s", "Falló un intento: %s"),
	plantilla("Retrying in a moment: %s", "Reintentando en un momento: %s"),
	plantilla("It will retry on its own: %s", "Se reintenta sola: %s"),
	plantilla("couldn’t talk to %s: the connection failed", "no pude hablar con %s: la conexión falló"),
	plantilla("couldn’t talk to %s: that server can’t be found", "no pude hablar con %s: no se encuentra ese servidor"),
	plantilla("%s took too long to answer", "%s tardó demasiado en contestar"),
	plantilla("%s answered %d: %s", "%s respondió %d: %s"),
	t("We couldn’t read the saved token. Resume with a new token.", "No se pudo leer el token guardado. Reanuda con un token nuevo."),
	t("The migration source isn’t valid.", "El origen de la migración no es válido."),
	t("We couldn’t check the source server.", "No se pudo comprobar el servidor de origen."),
	plantilla("Left out: items too large, skipped: %d", "Quedó fuera: elementos demasiado grandes, que se saltaron: %d"),
	t("The server has had no memory for this step for a week. What was brought so far is already in the project.", "El servidor lleva una semana sin memoria para esta pieza. Lo traído hasta aquí ya está en el proyecto."),
	t("The server has had no disk space for this step for a week. What was brought so far is already in the project.", "El servidor lleva una semana sin sitio en disco para esta pieza. Lo traído hasta aquí ya está en el proyecto."),
	t("The source is still asking to wait after a week. What was brought so far is already in the project.", "El origen sigue pidiendo esperar después de una semana. Lo traído hasta aquí ya está en el proyecto."),
	plantilla("%s. What was brought so far is already in the project: resume the migration to continue.", "%s. Lo traído hasta aquí ya está en el proyecto: reanuda la migración para seguir."),
	t("Migration done", "Migración lista"),
	plantilla("Request limit reached (without a token, GitHub allows 60 an hour). It continues on its own in %d min, at %s UTC.", "Se llegó al límite de peticiones (sin token, GitHub da 60 por hora). Sigue sola en %d min, a las %s UTC."),
	plantilla("The source’s request limit was reached. It continues on its own in %d min, at %s UTC.", "Se llegó al límite de peticiones del origen. Sigue sola en %d min, a las %s UTC."),
	t("Retrying", "Reintentando"),
	t("Skipped: the source requires a token to read it. To bring it, migrate into this project again with a read-only token.", "Se omitió: el origen pide un token para leerlo. Para traerlo, repite la migración hacia este proyecto con un token de solo lectura."),
	t("The migration doesn’t have a target project yet.", "La migración no tiene proyecto de destino todavía."),
	plantilla("This migration included “%s”, which is no longer brought over. Start another migration into the project.", "Esta migración traía «%s», que ya no se trae. Empieza otra migración hacia el proyecto."),
	t("The issue manager isn’t connected.", "El gestor de issues no está conectado."),
	plantilla("%d confidential issues aren’t brought over", "%d issues confidenciales no se traen"),
	plantilla("We couldn’t record “%s”.", "No se pudo anotar «%s»."),
	t("another site", "otro sitio"),
	plantilla("jighub doesn’t accept that label: %s", "jighub no admite esa etiqueta: %s"),
	t("This source can’t bring issues yet.", "Este origen todavía no sabe traer issues."),
	plantilla("%d in the list were pull requests: they’re brought over in their own step", "%d de la lista eran pull requests: se traen en su paso"),
	t("Without a token, GitLab doesn’t give the comments", "Sin token, GitLab no da los comentarios"),
	t("We couldn’t check which branches and merges were left out: the source set a request limit", "No se pudo mirar qué ramas y fusiones quedaron fuera: el origen puso un límite de peticiones"),
	t("A branch at the origin that wasn’t brought over: the trunk comes from a single branch", "Rama del origen que no se trajo: el tronco sale de una sola rama"),
	t("More branches at the origin weren’t brought over", "Hay más ramas en el origen que no se trajeron"),
	t("Merges are flattened: the trunk is a single line, one change after another", "Las fusiones quedan aplanadas: el tronco es una sola línea, un cambio tras otro"),
	plantilla("Already here as proposal #%d: what happened later at the origin doesn’t change it", "Ya está aquí como propuesta #%d: lo que pasó después en el origen no la cambia"),
	plantilla("Didn’t come in as a proposal, it stays as an open issue: %s", "No entró como propuesta, queda como issue abierto: %s"),
	t("it was already here as an issue", "ya estaba como issue"),
	t("conflicts: its starting point isn’t in the trunk", "choca: su punto de partida no está en el tronco"),
	t("it targets a branch that isn’t the main one", "apunta a una rama que no es la principal"),
	t("the origin no longer has its commits", "el origen ya no tiene sus commits"),
	t("it changes too much to be brought over", "cambia demasiado para traerlo"),
	t("it brings a symbolic link or a submodule", "trae un enlace simbólico o un submódulo"),
	t("the origin doesn’t let its changes be read", "el origen no deja leer sus cambios"),
	t("the project’s key check stops it", "el freno de claves del proyecto la detiene"),
	plantilla("%d link between issues", "%d relación entre issues"),
	plantilla("%d links between issues", "%d relaciones entre issues"),
	plantilla("%d image copied", "%d imagen copiada"),
	plantilla("%d images copied", "%d imágenes copiadas"),
	plantilla("%d file copied", "%d archivo copiado"),
	plantilla("%d files copied", "%d archivos copiados"),
	plantilla("Couldn’t bring it over: %s", "No se pudo traer: %s"),
	plantilla("Left out: %s", "Quedó fuera: %s"),
	plantilla("Not copied: %s", "No se copió: %s"),
	t("A limit was reached: the rest was left out", "Se llegó a un tope: lo que faltaba quedó fuera"),
	t("jighub has no connection to jigd to locate the commits.", "jighub no tiene conexión con jigd para ubicar los commits."),
	plantilla("%s Its attachments (%d) weren’t brought over.", "%s Sus adjuntos (%d) no se trajeron."),
	plantilla("It’s a draft on %s: there’s no published release to migrate. Its notes stay here.", "Es un borrador en %s: no tiene versión publicada que migrar. Sus notas quedan aquí."),
	t("The tag name can’t be used as a jig marker.", "El nombre de la etiqueta no sirve como marcador de jig."),
	plantilla("%s didn’t say which commit the tag “%s” points to: the release has no marker.", "%s no dijo a qué commit apunta la etiqueta «%s»: la versión queda sin marcador."),
	plantilla("The tag points to commit %s, which isn’t on jig’s trunk (jig’s git mirror hadn’t exported %d changes): the release has no marker.", "La etiqueta apunta al commit %s, que no aparece en el tronco de jig (el espejo git de jig no había exportado %d cambios): la versión queda sin marcador."),
	plantilla("The tag points to commit %s, which isn’t on jig’s trunk: the release has no marker.", "La etiqueta apunta al commit %s, que no aparece en el tronco de jig: la versión queda sin marcador."),
	plantilla("The tag points to commit %s, from a branch that reached jig’s trunk at @%d. The content of @%d isn’t the tag’s: the release has no marker.", "La etiqueta apunta al commit %s, de una rama que llegó al tronco de jig en @%d. El contenido de @%d no es el de la etiqueta: la versión queda sin marcador."),
	plantilla("The tag points to commit %s, from a branch that reached jig’s trunk at @%d. The content of @%d isn’t the tag’s: the release stays as a draft, without a marker.", "La etiqueta apunta al commit %s, de una rama que llegó al tronco de jig en @%d. El contenido de @%d no es el de la etiqueta: la versión queda como borrador, sin marcador."),
	plantilla("Couldn’t read the whole git history of the source: %s", "No se pudo leer toda la historia de git del origen: %s"),
	plantilla("only the newest %d commits of the history were read", "se leyeron los %d commits más nuevos de la historia"),
	t("The name can’t be used as a jig marker.", "El nombre no sirve como marcador de jig."),
	plantilla("It points to commit %s, which isn’t on jig’s trunk.", "Apunta al commit %s, que no está en el tronco de jig."),
	plantilla("It points to commit %s, from a branch that reached jig’s trunk at @%d: a marker there wouldn’t be that content.", "Apunta al commit %s, de una rama que llegó al tronco de jig en @%d: un marcador ahí no sería ese contenido."),
	plantilla("Its name ends up the same as “%s”, which already has the marker.", "Su nombre queda igual que el de «%s», que ya tiene el marcador."),
	plantilla("%d attachment", "%d adjunto"),
	plantilla("%d attachments", "%d adjuntos"),
	plantilla("%d attachment left out (see the notes)", "%d adjunto sin traer (mira las notas)"),
	plantilla("%d attachments left out (see the notes)", "%d adjuntos sin traer (mira las notas)"),
	t("no room left for more", "no queda espacio para más"),
	plantilla("%d attachment left out. %s", "%d adjunto quedó sin traer. %s"),
	plantilla("%d attachments left out. %s", "%d adjuntos quedaron sin traer. %s"),
	plantilla("%d tag without a release as a marker", "%d etiqueta sin versión como marcador"),
	plantilla("%d .sha256 sum jighub already computes", "%d suma .sha256 que jighub ya calcula"),
	plantilla("%d .sha256 sums jighub already computes", "%d sumas .sha256 que jighub ya calcula"),
	plantilla("%d tags without a release as markers", "%d etiquetas sin versión como marcadores"),
	plantilla("a migration brings at most %d %s (migrate again to continue)", "una migración trae como mucho %d %s (vuelve a migrar para seguir)"),
	plantilla("only %d labels are brought over", "solo se traen %d etiquetas"),
	plantilla("only %d milestones are brought over", "solo se traen %d hitos"),
	t("an import limit was reached", "se llegó a un tope de la importación"),
	plantilla("It was merged on %s, but its merge commit %s isn’t on jig’s trunk: it stays as a closed issue.", "Se unió en %s, pero su commit de fusión %s no aparece en el tronco de jig: queda como issue cerrado."),
	plantilla("%d new", "%d nuevo"),
	plantilla("%d new", "%d nuevos"),
	plantilla("%d already there", "%d ya estaba"),
	plantilla("%d already there", "%d ya estaban"),
	plantilla("%d not linked", "%d sin enlazar"),
	plantilla("%d failed", "%d falló"),
	plantilla("%d failed", "%d fallaron"),
	t("nothing to bring over", "nada que traer"),
	t("The project no longer exists.", "El proyecto ya no existe."),
	t("Couldn’t queue it. Request another one.", "No se pudo encolar. Pide otra."),
	t("It didn’t finish preparing. Request another one.", "No se terminó de preparar. Pide otra."),
	plantilla("It doesn’t fit in the organization’s space: %s", "No cabe en el espacio de la organización: %s"),
	t("The project file is over the maximum size and can’t be prepared.", "El archivo del proyecto pasa del tamaño máximo y no se puede preparar."),
	plantilla("Markers aren’t included: %s", "Los marcadores no van: %s"),
	plantilla("Only %d markers are included.", "Solo van %d marcadores."),
	plantilla("Only %d incident notes are included.", "Solo van %d notas de incidentes."),
	plantilla("Only %d chapter titles are included.", "Solo van %d títulos de capítulo."),
	t("The cover image isn’t included: it isn’t PNG, JPEG, WebP or GIF.", "La imagen de portada no va: no es PNG, JPEG, WebP ni GIF."),
	plantilla("The destination address isn’t valid anymore: %s", "La dirección del destino ya no es válida: %s"),
	t("check it.", "revísala."),
	plantilla("The project’s history is over %d MB, the most this installation pushes: nothing was sent.", "La historia del proyecto pasa de %d MB, lo más que envía esta instalación: no se envió nada."),
	EntregaEExportSoloDueno,
	t("The account that scheduled it no longer exists", "la cuenta que lo programó ya no existe"),
	t("The account that scheduled it is disabled", "la cuenta que lo programó está desactivada"),
	t("The session it was scheduled with was closed and the organization requires SSO", "la sesión con la que se programó se cerró y la organización exige SSO"),
	t("The session it was scheduled with was closed and the organization limits how long a session lasts", "la sesión con la que se programó se cerró y la organización limita cuánto vale una sesión"),
	t("The credential it was scheduled with no longer exists", "la credencial con la que se programó ya no existe"),
	t("The token it was scheduled with is revoked", "el token con el que se programó está revocado"),
	t("The token it was scheduled with expired", "el token con el que se programó venció"),
	t("The project is archived", "el proyecto está archivado"),
	t("The account is blocked in the project", "la cuenta está bloqueada en el proyecto"),
	plantilla("%s can no longer publish releases in this project (%s)", "%s ya no puede publicar versiones en este proyecto (%s)"),
	plantilla("%s can no longer publish releases in this project", "%s ya no puede publicar versiones en este proyecto"),
	EntregaFMigPronto,
	EntregaFPiezaEtiquetas, EntregaFPiezaHitos, EntregaFPiezaIssues, EntregaFPiezaVersiones, EntregaFPiezaPulls, EntregaFPiezaPullsTodos, EntregaFPiezaMerges,
	EntregaFPiezaDiscusiones,
}

var entregaEFormas = func() []*regexp.Regexp {
	out := make([]*regexp.Regexp, len(entregaEGuardables))
	for i, x := range entregaEGuardables {
		p := strings.NewReplacer("%s", "(.+?)", "%d", `(\d+)`).Replace(regexp.QuoteMeta(x.En(idioma.ES)))
		out[i] = regexp.MustCompile("(?s)^" + p + "$")
	}
	return out
}()

var entregaEParentesis = regexp.MustCompile(`(?s)^(.+) \(([^()]*)\)$`)

// EntregaEGuardados es EntregaEGuardado de cada uno.
func EntregaEGuardados(ctx context.Context, stored []string) []string {
	out := make([]string, len(stored))
	for i, s := range stored {
		out[i] = EntregaEGuardado(ctx, s)
	}
	return out
}

// EntregaEGuardado es un texto guardado (de una migración, una exportación o un envío) en el idioma de ctx; lo que no se
// reconoce, como está.
func EntregaEGuardado(ctx context.Context, stored string) string {
	if idioma.Actual(ctx) == idioma.ES {
		return stored
	}
	out, _ := entregaEDicho(ctx, stored)
	return out
}

// entregaEDicho traduce s y dice si lo reconoció.
func entregaEDicho(ctx context.Context, s string) (string, bool) {
	for i, re := range entregaEFormas {
		m := re.FindStringSubmatch(s)
		if m == nil {
			continue
		}
		args := make([]any, len(m)-1)
		for j, v := range m[1:] {
			args[j], _ = entregaEDicho(ctx, v)
		}
		if len(args) == 0 {
			return entregaEGuardables[i].T(ctx), true
		}
		return fmt.Sprintf(strings.ReplaceAll(entregaEGuardables[i].T(ctx), "%d", "%s"), args...), true
	}
	if head, rest, ok := strings.Cut(s, ": "); ok { // «Pieza: lo que pasó»
		if title, known := entregaEDicho(ctx, head); known {
			said, _ := entregaEDicho(ctx, rest)
			return title + ": " + said, true
		}
	}
	if m := entregaEParentesis.FindStringSubmatch(s); m != nil { // «detalle (cuentas)»
		if counts, known := entregaEDicho(ctx, m[2]); known {
			head, _ := entregaEDicho(ctx, m[1])
			return head + " (" + counts + ")", true
		}
	}
	for _, sep := range []string{"; ", ", "} {
		parts := strings.Split(s, sep)
		if len(parts) < 2 {
			continue
		}
		all := true
		for i := range parts {
			said, known := entregaEDicho(ctx, parts[i])
			parts[i], all = said, all && known
		}
		if all {
			return strings.Join(parts, sep), true
		}
	}
	return s, false
}
