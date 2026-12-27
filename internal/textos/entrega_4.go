package textos

import "jighub/internal/idioma"

// Entrega, cuarta tanda: migraciones, exportaciones, paquetes, versiones, verificación y lo que se trae de fuera.

// ---------- exportar el proyecto: la historia del código ----------

var (
	EntregaDHistoryContents   = t("It includes the signature emails of every commit (the ones it brought from Git), as they arrived, and everything that ever landed on the main trunk, including what was deleted later, keys included. It doesn’t include other trunks or tags.", "Lleva los correos de las firmas de cada confirmación (los que trajera de Git), tal como llegaron, y todo lo que alguna vez entró en el tronco principal, también lo borrado después, claves incluidas. No lleva los otros troncos ni etiquetas.")
	EntregaDHistWhereServer   = t("On this jighub’s jig server machine, with the same user and JIG_HOME as jigd. It can’t be done from your computer: `jig clone` only brings the tip, without history. If you don’t have access to that server, ask whoever administers it.", "En la máquina del servidor de jig de este jighub, con el mismo usuario y JIG_HOME que jigd. Desde tu equipo no se puede: `jig clone` trae solo la punta, sin historia. Si no entras en ese servidor, pídeselo a quien lo administra.")
	EntregaDHistResultServer  = idioma.Nuevo1[string]("A git repository in %s (a new or empty folder where jigd can write), main branch, with one commit for each @N of the main trunk. That machine needs git.", "Un repositorio git en %s (carpeta nueva o vacía donde jigd pueda escribir), rama main, con una confirmación por cada @N del tronco principal. Hace falta git en esa máquina.")
	EntregaDHistPrivateServer = t("If jig.toml has [export] private paths, the command refuses; with --include-private they’re included too, and that copy isn’t published.", "Si jig.toml tiene rutas [export] private, la orden se niega; con --include-private salen también, y esa copia no se publica.")
	EntregaDHistWhereLocal    = t("On your computer, with jig and git installed. `jig login` is done once per machine; `jig clone` doesn’t work for this: it only brings the tip.", "En tu equipo, con jig y git instalados. `jig login` se hace una vez por máquina; `jig clone` no sirve para esto: trae solo la punta.")
	EntregaDHistResultLocal   = idioma.Nuevo1[string]("A git repository in %s (a new or empty folder), main branch, with one commit for each @N of the main trunk. Running it again only adds what’s new. Do it before deleting your account: afterwards you won’t be able to sign in.", "Un repositorio git en %s (carpeta nueva o vacía), rama main, con una confirmación por cada @N del tronco principal. Repetirlo solo añade lo nuevo. Hazlo antes de darte de baja: después ya no podrás entrar.")
	EntregaDHistPrivateLocal  = idioma.Nuevo2[string, string]("If the command refuses ([export] private paths in jig.toml or another rule), ask whoever administers the jig server: on their machine it’s `jig git export --project %s %s`.", "Si la orden se niega (rutas [export] private en jig.toml u otra regla), pídeselo a quien administra el servidor de jig: en su máquina es `jig git export --project %s %s`.")
	EntregaDHistNotAsked      = t("It wasn’t requested when preparing this file: the history box was unchecked.", "No se pidió al preparar este archivo: la casilla de la historia iba sin marcar.")
	EntregaDHistOnServer      = t("on the jig server machine", "en la máquina del servidor de jig")
	EntregaDHistFromYours     = t("from your computer", "desde tu equipo")
	EntregaDHistMissing       = idioma.Nuevo3[string, string, string]("The code history isn’t included: %s How to take it with you, %s: %s", "La historia del código no va: %s Cómo llevártela, %s: %s")
	EntregaDHistCannotAsk     = t("this server can’t request it.", "este servidor no puede pedirla.")
	EntregaDHistTooBig        = t("it doesn’t fit in the file.", "no cabe en el archivo.")
	EntregaDHistNotDelivered  = t("jig didn’t deliver it this time. Request another export.", "jig no la entregó esta vez. Pide otra exportación.")
	EntregaDHistNoChanges     = t("the project doesn’t have any changes yet.", "el proyecto todavía no tiene cambios.")
	EntregaDHistOrgSpace      = t("it doesn’t fit in the organization’s space.", "no cabe en el espacio de la organización.")
)

// ---------- exportar el proyecto y los datos de la organización ----------

var (
	EntregaDExportFailed          = t("Couldn’t prepare the file. Request another one; if it happens again, tell whoever administers the installation.", "No se pudo preparar el archivo. Pide otra; si se repite, avisa a quien administra la instalación.")
	EntregaDAuditExportAsked      = t("Asked to export the project", "Pidió exportar el proyecto")
	EntregaDAuditExportReady      = t("A project export was prepared", "Se preparó una exportación del proyecto")
	EntregaDAuditExportFailed     = t("A project export wasn’t prepared", "No se preparó una exportación del proyecto")
	EntregaDAuditExportDownloaded = t("Downloaded a project export", "Descargó una exportación del proyecto")
	EntregaDCodeUnsure            = t("jighub can’t be sure which code belongs to this record.", "jighub no puede asegurar cuál es el código de este registro.")
	EntregaDMarkersUnsure         = t("jighub can’t be sure which ones belong to this record.", "jighub no puede asegurar cuáles son los de este registro.")
	EntregaDNotInJig              = t("the project isn’t in jig.", "el proyecto no está en jig.")
	EntregaDOverLimit             = idioma.Nuevo2[int, string]("it’s over the limit of %d files or %s.", "pasa del tope de %d archivos o %s.")
	EntregaDNoBundle              = t("this jighub’s jigd doesn’t know how to deliver it yet.", "el jigd de este jighub todavía no sabe entregarla.")
	EntregaDOverBundle            = idioma.Nuevo1[string]("it’s over %s, the most that fits in this file.", "pasa de %s, lo más que cabe en este archivo.")
	EntregaDPrivatePaths          = t("some change carried a path that jig.toml marks [export] private, and jig won’t release that history.", "algún cambio llevó una ruta que jig.toml marca [export] private, y jig no deja salir esa historia así.")
	EntregaDPrivateContent        = t("the jig server’s export rules found content that can’t leave; the command will keep refusing until whoever administers the server reviews them.", "las reglas de exportación del servidor de jig encontraron contenido que no puede salir; la orden se negará igual hasta que quien administra el servidor las revise.")
	EntregaDExportTitle           = t("Export the project", "Exportar el proyecto")
	EntregaDNoExports             = t("We couldn’t read the exports", "No pudimos leer las exportaciones")
	EntregaDNoExportsDot          = t("We couldn’t read the exports.", "No pudimos leer las exportaciones.")
	EntregaDOurFaultLog           = t("It’s our fault; check the server log.", "Es un fallo nuestro; mira el registro del servidor.")
	EntregaDPreparing             = t("The file is being prepared. You can close this page and come back later.", "Se está preparando el archivo. Puedes cerrar esta página y volver luego.")
	EntregaDNoRequest             = t("We couldn’t request the export.", "No pudimos pedir la exportación.")
	EntregaDNoOpen                = t("We couldn’t open the file", "No pudimos abrir el archivo")
	EntregaDAuditOrgExport        = t("Downloaded the organization’s data", "Descargó los datos de la organización")
	EntregaDOwnersOnly            = t("Owners only", "Solo para dueños")
	EntregaDOwnersDownload        = t("The organization’s owners download its data.", "Los datos de la organización los descargan sus dueños.")
	EntregaDNoData                = t("We couldn’t gather the data", "No pudimos juntar los datos")
	EntregaDOurFaultRetry         = t("It’s our fault; try again.", "Es un fallo nuestro; inténtalo de nuevo.")
	EntregaDExportIntro           = t("Take the code, issues, proposals, discussions, releases and wiki with you in one file.", "Llevarte el código, los issues, las propuestas, las discusiones, las versiones y la wiki en un archivo.")
	EntregaDPrepareFile           = t("Prepare a file", "Preparar un archivo")
)

// ---------- variables de un entorno ----------

var (
	EntregaDVarLine   = idioma.Nuevo1[int]("Line %d of the variables isn’t “NAME=value”.", "La línea %d de las variables no es «NOMBRE=valor».")
	EntregaDVarRepeat = idioma.Nuevo1[int]("Line %d repeats a variable.", "La línea %d repite una variable.")
	EntregaDVarMax    = idioma.Nuevo1[int]("An environment allows at most %d variables.", "Un entorno admite %d variables como mucho.")
	EntregaDVarName   = t("Variable names use letters, numbers and “_”, and don’t start with a number (up to 64).", "Los nombres de variable llevan letras, números y «_», sin empezar por número (hasta 64).")
	EntregaDVarValue  = idioma.Nuevo2[string, int]("The value of %s allows one line of %d characters.", "El valor de %s admite una línea de %d caracteres.")
	EntregaDVarSecret = idioma.Nuevo1[string]("%s looks like a key or a password, and everyone who can see the project can read the variables. Keep secrets where the script runs.", "%s parece una clave o una contraseña, y las variables las lee todo el que ve el proyecto. Los secretos déjalos donde corre el guion.")
)

// ---------- jigd ----------

var (
	EntregaDTooLargeToCreate = t("the files don’t fit in a project_create request", "los archivos no caben en una petición de project_create")
)

// ---------- pruebas que rozan una ruta ----------

var (
	EntregaDRouteLimitTests = t("jig doesn’t say which tests cover a file: these are the changes that touched the path and that it blamed for a break. A change touches several files, so it doesn’t prove it was this one.", "jig no dice qué pruebas cubren un archivo: esto son los cambios que tocaron la ruta y a los que atribuyó una rotura. Un cambio toca varios archivos, así que no prueba que fuera este.")
	EntregaDRouteLimitScope = t("Only what jig delivers: the last 20 reverts and the likely culprits of the last 20 incidents, on the main trunk.", "Solo lo que jig entrega: las últimas 20 reversiones y los culpables probables de los últimos 20 incidentes, del tronco principal.")
)

// ---------- aviso de una reversión del servidor ----------

var (
	EntregaDServerReverted   = idioma.Nuevo2[string, string]("The server reverted %s in %s", "El servidor revirtió %s en %s")
	EntregaDRevertRemovedOne = t("The revert removed 1 file.\n", "La reversión quitó 1 archivo.\n")
	EntregaDRevertRemoved    = idioma.Nuevo1[int]("The revert removed %d files.\n", "La reversión quitó %d archivos.\n")
)

// ---------- versiones: la última y de qué tronco sale ----------

var (
	EntregaDLatestOnly           = t("Only a published release that isn’t a pre-release can be marked as latest.", "Solo una versión publicada que no sea preliminar se marca como la última.")
	EntregaDLatestWithdrawn      = idioma.Nuevo1[string]("“%s” is withdrawn: it can’t be marked as latest.", "«%s» está retirada: no se marca como la última.")
	EntregaDReleaseTx            = idioma.Nuevo1[uint64]("The release’s @N must exist on the trunk (the latest is @%d).", "El @N de la versión debe existir en el tronco (el último es @%d).")
	EntregaDReleaseProposalTrunk = idioma.Nuevo1[string]("“%s” is a proposal’s trunk: a release comes from the main trunk or from a release trunk.", "«%s» es el tronco de una propuesta: una versión sale de principal o del tronco de una versión.")
	EntregaDReleaseNoTrunk       = idioma.Nuevo1[string]("There’s no trunk “%s” in this project to cut a release from.", "No hay un tronco «%s» en este proyecto del que cortar una versión.")
	EntregaDReleaseTrunkTx       = idioma.Nuevo3[string, string, uint64]("The release’s change must exist on the trunk %s (the latest is %s@%d).", "El cambio de la versión debe existir en el tronco %s (el último es %s@%d).")
	EntregaDReleaseOnlyMain      = t("This jighub can’t read another trunk’s history: releases only come from the main trunk.", "Este jighub no puede leer la historia de otro tronco: la versión solo sale de principal.")
	EntregaDReleaseOtherLines    = idioma.Nuevo2[string, string]("“%s” and “%s” are on different lines: there’s no summary from one to the other.", "«%s» y «%s» son de líneas distintas: no hay un resumen de una a otra.")
)

// ---------- paquetes en la web ----------

var (
	EntregaDPkgFailed    = t("Couldn’t complete the operation.", "No se pudo completar la operación.")
	EntregaDPkgOverLimit = t("The upload is over the limit.", "La subida pasa del tope.")
)

// ---------- trabajar desde otra máquina ----------

var (
	EntregaDStepInstall       = t("Install jig", "Instala jig")
	EntregaDStepInstallNote   = t("Puts jig in ~/.jig/bin, without sudo and without touching your shell files. It’s for Macs with Apple Silicon (not Intel) and Linux x86_64 with Ubuntu 24.04 or newer; on Windows, do everything inside WSL2 (wsl --install).", "Deja jig en ~/.jig/bin, sin sudo y sin tocar los archivos de tu shell. Es para Mac con Apple Silicon (no con Intel) y Linux x86_64 con Ubuntu 24.04 o igual de nuevo; en Windows, haz todo dentro de WSL2 (wsl --install).")
	EntregaDStepPath          = t("Add it to your PATH", "Ponlo en tu PATH")
	EntregaDStepPathNote      = t("That line only lasts for this terminal. So you don’t have to repeat it, add it to ~/.zshrc (zsh) or ~/.bashrc (bash; on a Mac, ~/.bash_profile). In fish: fish_add_path ~/.jig/bin.", "Esa línea vale solo para esta terminal. Para no repetirla, añádela a ~/.zshrc (zsh) o ~/.bashrc (bash; en Mac, ~/.bash_profile). En fish: fish_add_path ~/.jig/bin.")
	EntregaDStepLogin         = t("Sign in from your computer", "Entra desde tu equipo")
	EntregaDStepLoginNote     = idioma.Nuevo1[string]("It gives you a code that you approve here, in “Connect a machine” (/dispositivo). Leave “Land changes on the trunk” checked. An agent can’t approve it: it passes the code to whoever is responsible for it, who picks the agent in “On behalf of”. If your company uses its own certificate and jig doesn’t trust it, run it again with --ca <file> (the certificate of its authority, which your administrator gives you): it’s saved for the other commands. On a public project, if you’re not going to land changes, skip this step and try the next one. If it asks you to sign in, this installation doesn’t allow getting the code with jig without a role: fork the project and clone your copy, or change it from the web (“Edit”) or with “%s archivo cambiar”. Either way it arrives as a proposal.", "Te da un código que apruebas aquí, en «Conectar una máquina» (/dispositivo). Deja marcado «Entrar cambios al tronco». Un agente no puede aprobarlo: le pasa el código a quien responde por él, que en «En nombre de» elige el agente. Con un certificado propio de tu empresa, si jig no se fía, repite con --ca <archivo> (el certificado de su autoridad, que te da quien administra): queda guardado para las demás órdenes. En un proyecto público, si no vas a entrar cambios, sáltate este paso y prueba el siguiente. Si pide entrar, esta instalación no deja traer el código con jig sin un rol: deriva el proyecto y trae tu copia, o cámbialo desde la web («Editar») o con «%s archivo cambiar». De las dos formas llega como propuesta.")
	EntregaDStepLoginPropose  = t("It gives you a code that you approve in “Connect a machine” (/dispositivo). It’s for getting the code; to propose you don’t need to land changes on the trunk.", "Te da un código que apruebas en «Conectar una máquina» (/dispositivo). Es para traer el código; para proponer no hace falta entrar cambios al tronco.")
	EntregaDStepLoginFirst    = t("It gives you a code that you approve here, in “Connect a machine” (/dispositivo). Leave “Land changes on the trunk” checked. An agent can’t approve it: it passes the code to whoever is responsible for it, who picks the agent in “On behalf of”. If your company uses its own certificate and jig doesn’t trust it, run it again with --ca <file> (the certificate of its authority, which your administrator gives you): it’s saved for the other commands. Then create or open a project: its “Work on your machine” has the commands to get its code.", "Te da un código que apruebas aquí, en «Conectar una máquina» (/dispositivo). Deja marcado «Entrar cambios al tronco». Un agente no puede aprobarlo: le pasa el código a su responsable, que lo elige en «En nombre de». Si tu empresa usa un certificado propio y jig no se fía, repítelo con --ca <archivo> (el certificado de su autoridad, que te da quien administra): queda guardado para las demás órdenes. Después crea o abre un proyecto: en «Trabajar en tu máquina» están las órdenes para traer su código.")
	EntregaDStepLoginUpload   = idioma.Nuevo1[string]("It gives you a code that you approve here, in “Connect a machine” (/dispositivo): under “In which projects”, check %s or choose “All”. If you had signed in before creating this project, run it again: that permission doesn’t include it.", "Te da un código que apruebas aquí, en «Conectar una máquina» (/dispositivo): en «En qué proyectos», marca %s o elige «Todos». Si entraste antes de crear este proyecto, repítelo: aquel permiso no lo incluye.")
	EntregaDStepClone         = t("Get the project", "Trae el proyecto")
	EntregaDStepCloneNote     = t("Once per project. It keeps a copy inside ~/.jig: nothing appears in the folder you’re in. If it says it doesn’t exist or that you don’t have access, you have no role on the project: if you were invited, open the link and press Accept; if it’s public, fork it and clone your copy; otherwise, ask whoever maintains it.", "Una vez por proyecto. Guarda una copia dentro de ~/.jig: en la carpeta donde estás no aparece nada. Si dice que no existe o que no tienes acceso, no tienes rol en el proyecto: si te invitaron, abre el enlace y pulsa Aceptar; si es público, derívalo y trae tu copia; si no, pídelo a quien lo mantiene.")
	EntregaDStepFolder        = t("Ask for a folder for the task and go into it", "Pide una carpeta para la tarea y entra en ella")
	EntregaDTaskPlaceholder   = t("describe the task", "describe la tarea")
	EntregaDStepFolderNote    = t("It leaves you inside a new folder with the files. Open it in your editor, or give it to your agent, and make the changes there.", "Te deja dentro de una carpeta nueva con los archivos. Ábrela en tu editor, o dásela a tu agente, y haz ahí los cambios.")
	EntregaDStepSync          = t("Get what’s new", "Trae lo nuevo")
	EntregaDStepSyncNote      = t("Inside your folder, when others have landed changes.", "Dentro de tu carpeta, cuando otros hayan entrado cambios.")
	EntregaDStepLand          = t("Land the change on the trunk", "Entra el cambio al tronco")
	EntregaDLandPlaceholder   = t("why you are making it", "por qué lo haces")
	EntregaDStepLandNote      = idioma.Nuevo2[string, string]("The change lands on the server. If it conflicts with another one, resolve it in your folder and run it again. If the task is an issue, claim it first (“I’ll take it” on its page) and write “cierra #12” in the reason, with its number. What landed shows up in the project’s Trunk with its @N, and reviews of your work arrive in Notifications. Without the Contributor role it won’t land: propose what’s in your folder with “%s propuesta abrir %s --titulo T --carpeta .” (the steps are in “How to contribute”) or from the web.", "El cambio entra en el servidor. Si choca con otro, resuélvelo en tu carpeta y repite. Si la tarea es un issue, apártalo antes («Me encargo» en su página) y escribe «cierra #12» en el motivo, con su número. Lo que entró sale en el Tronco del proyecto con su @N, y lo que te revisen llega a Avisos. Sin el rol de Contribuidor no entra: propón lo de tu carpeta con «%s propuesta abrir %s --titulo T --carpeta .» (los pasos, en «Cómo contribuir») o desde la web.")
	EntregaDStepRelease       = t("Release the folder when you’re done", "Libera la carpeta al terminar")
	EntregaDStepInstallJh     = idioma.Nuevo1[string]("Install %s", "Instala %s")
	EntregaDStepInstallJhNote = idioma.Nuevo1[string]("Puts %s in ~/.local/bin, without sudo. If that folder isn’t in your PATH, the installer prints the line to run before the next step.", "Deja %s en ~/.local/bin, sin sudo. Si esa carpeta no está en tu PATH, el instalador dice la línea que hay que ejecutar antes del paso siguiente.")
	EntregaDStepEnter         = t("Sign in with your account", "Entra con tu cuenta")
	EntregaDStepLandForkNote  = idioma.Nuevo1[string]("The change lands in your fork, not in %s. If it conflicts with another one, resolve it in your folder and run it again. For it to reach the original, propose it.", "El cambio entra en tu derivado, no en %s. Si choca con otro, resuélvelo en tu carpeta y repite. Para que llegue al original, propónlo.")
	EntregaDStepEnterNote     = idioma.Nuevo2[string, string]("It gives you a code that you approve in /dispositivo. There, press “To propose changes” and check this project: on an account with no projects of its own nothing comes checked. An agent can’t approve it: it uses its own token, with “%s entrar %s --con-token < file”.", "Te da un código que apruebas en /dispositivo. Allí pulsa «Para proponer cambios» y marca este proyecto: en una cuenta sin proyectos propios no viene nada marcado. Un agente no puede aprobarlo: usa su propio token, con «%s entrar %s --con-token < archivo».")
	EntregaDStepPropose       = t("Propose what’s in your folder", "Propón lo de tu carpeta")
	EntregaDProposeTitle      = t("What changes", "Qué cambia")
	EntregaDProposeText       = t("Why, and how you tested it", "Por qué y cómo lo probaste")
	EntregaDStepProposeNote   = t("Inside the folder that “jig start” gave you, without “jig land”.", "Dentro de la carpeta que dio «jig start», sin «jig land».")
	EntregaDFirstTomlTask     = t("initial jig.toml", "jig.toml inicial")
)

// ---------- borrar en jig lo restaurado ----------

var (
	EntregaDRestoredUnknown     = t("we don’t know which jig project it was; check in jig whether it came back", "no se sabe qué proyecto de jig era; mira en jig si volvió")
	EntregaDRestoredNoIDs       = t("this jig doesn’t give project identifiers; update it and check whether it came back", "este jig no da identificadores de proyecto; actualízalo y mira si volvió")
	EntregaDRestoredReused      = t("the name now belongs to another project", "el nombre es ya de otro proyecto")
	EntregaDRestoredOtherRecord = t("jighub has another record of that jig project", "jighub tiene otro registro de ese proyecto de jig")
	EntregaDRestoredName        = t("jighub has that name registered and can’t tell whether it’s this project", "jighub tiene registrado ese nombre y no se sabe si es este proyecto")
	EntregaDRestoredChanged     = t("the name changed projects while it was being checked", "el nombre cambió de proyecto mientras se comprobaba")
)

// ---------- direcciones ssh y llaves de despliegue ----------

var (
	EntregaDBadSSH      = t("That ssh address isn’t understood. Paste the repository’s address, for example git@github.com:organization/project.git.", "Esa dirección ssh no se entiende. Pega la del repositorio, por ejemplo git@github.com:organizacion/proyecto.git.")
	EntregaDSSHPassword = t("Don’t paste passwords in the address: ssh signs in with the key that jighub generates.", "No pegues contraseñas en la dirección: por ssh se entra con la llave que genera jighub.")
	EntregaDSSHQuery    = t("The repository address doesn’t take “?” or “#”.", "La dirección del repositorio no lleva «?» ni «#».")
	EntregaDSSHPath     = t("The repository is missing, or the path has characters that aren’t allowed over ssh.", "Falta el repositorio o la ruta tiene caracteres que no se admiten por ssh.")
	EntregaDSSHDash     = t("No part of the path can start with “-”.", "Ningún tramo de la ruta puede empezar por «-».")
	EntregaDKeyGitHub   = t("GitHub: Settings → Deploy keys → Add deploy key, checking “Allow write access”", "GitHub: Settings → Deploy keys → Add deploy key, marcando «Allow write access»")
	EntregaDKeyGitLab   = t("GitLab: Settings → Repository → Deploy keys, with write permission", "GitLab: Settings → Repository → Deploy keys, con permiso de escritura")
	EntregaDKeyOther    = t("the repository’s deploy keys on your git server, with write permission", "las llaves de despliegue del repositorio en tu servidor de git, con permiso de escritura")
)

// ---------- subir un repositorio a un proyecto vacío ----------

var (
	EntregaDNoUploadArchived = t("You can’t upload a repository to this project right now: it’s archived.", "Ahora no se puede subir un repositorio a este proyecto: está archivado.")
	EntregaDNoUploadClosed   = t("You can’t upload a repository to this project right now: it doesn’t accept changes from your account.", "Ahora no se puede subir un repositorio a este proyecto: no admite cambios desde tu cuenta.")
	EntregaDNoUploadReview   = t("You can’t upload a repository to this project right now: it requires review, and a history upload lands without it.", "Ahora no se puede subir un repositorio a este proyecto: exige revisión, y una subida de historia entra sin ella.")
	EntregaDNoUploadVeto     = idioma.Nuevo1[string]("You can’t upload a repository to this project right now: %s", "Ahora no se puede subir un repositorio a este proyecto: %s")
	EntregaDAlsoJh           = idioma.Nuevo1[string](" Also with jh, from that folder: %s", " También con jh, desde esa carpeta: %s")
	EntregaDAlsoJhOnce       = idioma.Nuevo3[string, string, string](" (first, once: curl -fsSL %s/jh/install.sh | sh and %s entrar %s).", " (antes, una vez: curl -fsSL %s/jh/install.sh | sh y %s entrar %s).")
	EntregaDThenMigrate      = t(" Once it’s up, its issues, releases and pull requests are brought over from /migrar/github (or /migrar/gitlab, /migrar/gitea and, pull requests only, /migrar/bitbucket).", " Cuando esté arriba, sus issues, versiones y pull requests se traen desde /migrar/github (o /migrar/gitlab, /migrar/gitea y, solo los pull requests, /migrar/bitbucket).")
	EntregaDBadCloneAddress  = t("The address has to be https, without a user, password, “?” or “#”, like https://github.com/organization/project. We don’t save or repeat it: type it again like that, or leave the field empty.", "La dirección tiene que ser https, sin usuario, clave, «?» ni «#», como https://github.com/organizacion/proyecto. No la guardamos ni la repetimos: escríbela otra vez así, o deja el campo vacío.")
	EntregaDCloneYours       = t("Clone your repository", "Clona tu repositorio")
	EntregaDCloneYoursNote   = t("If you already have the folder, skip this. Before “Upload your repository”, cd into the repository’s folder.", "Si ya tienes la carpeta, sáltalo. Antes de «Sube tu repositorio», entra con cd en la carpeta del repositorio.")
)

// ---------- paquetes: la web ----------

var (
	EntregaDPkgRetractedFlash = t("Version withdrawn. Its number stays used.", "Versión retirada. Su número queda gastado.")
	EntregaDPkgSettingSaved   = t("Setting saved.", "Ajuste guardado.")
	EntregaDAuditPkgPublished = t("Published a package", "Publicó un paquete")
	EntregaDAuditPkgRetracted = t("Withdrew a package version", "Retiró una versión de un paquete")
	EntregaDAuditPkgRestored  = t("Restored a package version from the trash", "Sacó de la papelera una versión de un paquete")
	EntregaDAuditPkgTagged    = t("Changed a package’s tags", "Cambió las etiquetas de un paquete")
	EntregaDAuditPkgSettings  = t("Changed how many versions a package keeps", "Cambió cuántas versiones conserva un paquete")
	EntregaDPackages          = t("Packages", "Paquetes")
	EntregaDPackagesOf        = idioma.Nuevo1[string]("Packages of %s", "Paquetes de %s")
	EntregaDNotDone           = t("Couldn’t do it", "No se pudo hacer")
	EntregaDInYour            = idioma.Nuevo1[string]("In your %s", "En tu %s")
	EntregaDPkgConfigIn       = idioma.Nuevo1[string](", in %s:\n", ", en %s:\n")
	EntregaDPkgFiles          = t("files", "archivos")
	EntregaDPkgKeepNumber     = t("Type a number, or leave it empty to keep them all.", "Escribe un número, o déjalo vacío para conservarlas todas.")
)

// ---------- verificación e incidentes ----------

var (
	EntregaDNoIncidents    = t("No incidents", "Sin incidentes")
	EntregaDVerification   = t("Verification", "Verificación")
	EntregaDGreenRuns      = idioma.Nuevo2[int, int]("%d of %d runs green", "%d de %d corridas en verde")
	EntregaDRevertedBy     = idioma.Nuevo2[uint64, uint64]("@%d → reverted by @%d", "@%d → revertido por @%d")
	EntregaDFixedBy        = idioma.Nuevo1[uint64](" → fixed by @%d", " → arreglado por @%d")
	EntregaDCantClaim      = t("You can’t claim this incident", "No puedes tomar este incidente")
	EntregaDNeedWriter     = t("You need to be a project member with write access.", "Hace falta ser miembro del proyecto con permiso de escritura.")
	EntregaDIncidentClosed = t("That incident is already closed", "Ese incidente ya está cerrado")
	EntregaDNothingToClaim = t("There’s nothing to claim.", "No hay nada que tomar.")
	EntregaDTakenByOther   = t("Someone else has it", "Ya lo tiene otro")
	EntregaDClaimFailed    = t("We couldn’t save that you claimed the incident", "No pudimos guardar que tomas el incidente")
	EntregaDCantRelease    = t("You can’t release this incident", "No puedes soltar este incidente")
	EntregaDOwnerOrManager = t("Only its owner or whoever manages the project.", "Solo su dueño o quien gestiona el proyecto.")
	EntregaDReleaseFailed  = t("We couldn’t release the incident", "No pudimos soltar el incidente")
)

// ---------- adjuntos de una versión ----------

var (
	EntregaDAttachBusy          = idioma.Nuevo3[int, int, int]("Other attachment uploads are running: at most %d per account, %d per address or organization and %d across the whole installation are allowed at once. Wait for one to finish and try again.", "Hay otras subidas de adjuntos en marcha: a la vez se admiten %d por cuenta, %d por dirección u organización y %d en toda la instalación. Espera a que termine alguna y vuelve a intentarlo.")
	EntregaDAttachPick          = t("Pick at least one file to upload.", "Elige al menos un archivo para subir.")
	EntregaDAttachSendFile      = t("The form must send a file.", "El formulario debe enviar un archivo.")
	EntregaDAttachEarlierSaved  = idioma.Nuevo1[int](" The %d before it were saved.", " Los %d anteriores sí quedaron guardados.")
	EntregaDAttachNotSaved      = t("The attachment wasn’t saved", "No se guardó el adjunto")
	EntregaDAttachTooMuch       = t("The form carries too much besides the files. Send only the files.", "El formulario trae demasiadas cosas además de los archivos. Envía solo los archivos.")
	EntregaDAttachNoJig         = t("We couldn’t check the space because jig isn’t responding. Try again in a moment.", "No se pudo comprobar el espacio porque jig no responde. Inténtalo de nuevo en un momento.")
	EntregaDAttachSlow          = t("The upload was arriving too slowly and was cut off. Try a better connection or upload the files one at a time.", "La subida llegaba demasiado despacio y se cortó. Prueba con una conexión mejor o sube los archivos de uno en uno.")
	EntregaDAttachOverLimit     = idioma.Nuevo1[string]("The upload is over the %s limit. Upload fewer files at a time.", "La subida pasa el tope de %s. Sube menos archivos cada vez.")
	EntregaDAttachCut           = t("The upload was cut off before it finished. Try again.", "La subida se cortó antes de terminar. Inténtalo de nuevo.")
	EntregaDAttachNamedNotSaved = idioma.Nuevo2[string, string]("“%s” wasn’t saved. %s", "No se guardó «%s». %s")
	EntregaDAttachSessionClosed = t("Your session ended while you were uploading. Sign in again and upload it again.", "Tu sesión se cerró mientras subías. Entra de nuevo y vuelve a subirlo.")
	EntregaDAttachNoProject     = t("You no longer have access to the project.", "El proyecto ya no está a tu alcance.")
	EntregaDAttachArchived      = t("The project was archived while you were uploading and is read-only.", "El proyecto se archivó mientras subías y es de solo lectura.")
	EntregaDAttachNoPermission  = t("You no longer have permission to save attachments here.", "Ya no tienes permiso para guardar adjuntos aquí.")
	EntregaDAttachDeleteFailed  = t("Couldn’t delete the attachment. It’s our fault; try again.", "No se pudo borrar el adjunto. Es un fallo nuestro; inténtalo otra vez.")
	EntregaDAttachRetry         = t("Try again in a moment.", "Vuelve a intentarlo en un momento.")
	EntregaDAttachUnavailable   = t("That attachment isn’t available", "Ese adjunto no está disponible")
)

// ---------- migrar: el formulario ----------

var (
	EntregaDMigUnavailable      = t("Migration isn’t available", "Migrar no está disponible")
	EntregaDMigNoService        = t("This installation started without the migration service. Restart it with the normal configuration.", "Esta instalación arrancó sin el servicio de migraciones. Reiníciala con la configuración normal.")
	EntregaDMigFrom             = idioma.Nuevo1[string]("Migrate from %s", "Migrar desde %s")
	EntregaDMigProjects         = t("Projects", "Proyectos")
	EntregaDMigTypeProject      = t("Type the project as organization/project.", "Escribe el proyecto como organización/proyecto.")
	EntregaDMigNoOrg            = idioma.Nuevo1[string]("There’s no organization called “%s”.", "No hay una organización llamada «%s».")
	EntregaDMigNoProject        = idioma.Nuevo1[string]("There’s no project called “%s”.", "No hay un proyecto llamado «%s».")
	EntregaDMigHintLabels       = t("Name, color and description. They’re shown with a colored dot and the name: color never goes alone.", "Nombre, color y descripción. Se pintan con un punto de color y el nombre: el color nunca va solo.")
	EntregaDMigHintMilestones   = t("Title, description, date and state.", "Título, descripción, fecha y estado.")
	EntregaDMigHintIssues       = t("With their comments, labels, milestone, assignees who already have an account here and the relations between them (sub-issues and blockers).", "Con sus comentarios, etiquetas, hito, responsables que ya tengan cuenta aquí y relaciones entre ellos (sub-issues y bloqueos).")
	EntregaDMigHintReleases     = t("Each release with its tag as a fixed marker of its commit’s @N, and its notes. If the commit isn’t on the trunk, the release is recorded without a marker and says why.", "Cada release con su etiqueta como marcador fijo del @N de su commit y sus notas. Si el commit no aparece en el tronco, la versión queda anotada sin marcador y se dice por qué.")
	EntregaDMigHintWiki         = t("The pages in Markdown, with the links between them. Files uploaded to the wiki aren’t brought over.", "Las páginas en Markdown, con sus enlaces entre ellas. Los archivos subidos a la wiki no se traen.")
	EntregaDMigHintDiscussions  = t("Categories, replies, the marked one and the state. Needs a token (on a fine-grained one, Discussions: read). Votes and reactions don’t come over.", "Categorías, respuestas, la marcada y el estado. Pide un token (en uno de permisos finos, Discussions: read). No entran votos ni reacciones.")
	EntregaDMigHintPulls        = idioma.Nuevo1[string]("Merged ones hang from the @N of their merge, with their description and conversation. Ones closed without merging become closed issues labeled “%s”.", "Los unidos cuelgan del @N de su fusión, con su descripción y su conversación. Los cerrados sin unir quedan como issues cerrados con la etiqueta «%s».")
	EntregaDMigTokenKept        = t(" It’s stored encrypted, deleted when the migration ends and never shown again.", " Se guarda cifrado, se borra al terminar la migración y nunca se vuelve a mostrar.")
	EntregaDMigGroupExample     = t("group/project", "grupo/proyecto")
	EntregaDMigOrgExample       = t("organization/project", "organizacion/proyecto")
	EntregaDMigWorkspaceExample = t("workspace/repository", "workspace/repositorio")
	EntregaDMigGitlabRepo       = t("As group/project or group/subgroup/project, or with the full address.", "Como grupo/proyecto o grupo/subgrupo/proyecto, o con la dirección completa.")
	EntregaDMigGitlabToken      = idioma.Nuevo1[string]("Without a token, %s applies its anonymous limit and the migration stops to wait each time it runs out; private projects aren’t visible. A read-only access token (read_api permission) removes that limit and brings the private ones.", "Sin token, %s aplica su límite anónimo y la migración se detiene a esperar cada vez que se agota; los proyectos privados no se ven. Un token de acceso de solo lectura (permiso read_api) quita ese tope y trae los privados.")
	EntregaDMigGitlabServer     = t("Empty means gitlab.com. For your own installation, its https address, like https://git.company.com or, under a subpath, https://company.com/gitlab. It only connects to public addresses.", "Vacío es gitlab.com. Para una instalación propia, su dirección https, como https://git.empresa.com o, si está bajo una subruta, https://empresa.com/gitlab. Solo se conecta a direcciones públicas.")
	EntregaDMigGiteaRepo        = t("The repository’s full address, or owner/repo if you type the server below.", "La dirección completa del repositorio, o dueño/repo si escribes el servidor abajo.")
	EntregaDMigGiteaToken       = t("Without a token only public repositories are visible. A read-only token (repositories, issues, organizations and users) brings the private ones.", "Sin token solo se ven los repositorios públicos. Un token de solo lectura (repositorios, issues, organizaciones y usuarios) trae los privados.")
	EntregaDMigGiteaServer      = t("The installation’s https address, like https://codeberg.org or, under a subpath, https://company.com/gitea. Not needed if you pasted the full address above. It only connects to public addresses.", "La dirección https de la instalación, como https://codeberg.org o, si está bajo una subruta, https://empresa.com/gitea. No hace falta si arriba pegaste la dirección completa. Solo se conecta a direcciones públicas.")
	EntregaDMigBitbucketRepo    = t("As workspace/repository or with the bitbucket.org address. Bitbucket Cloud has no tags or releases, and removed its issues and wikis in August 2026: pull requests are brought over.", "Como workspace/repositorio o con la dirección de bitbucket.org. Bitbucket Cloud no tiene etiquetas ni versiones, y retiró sus issues y sus wikis en agosto de 2026: se traen los pull requests.")
	EntregaDMigBitbucketToken   = t("Without a token only public repositories are visible, with 60 requests per hour. An Atlassian API token or a read-only access token (repositories and pull requests) brings the private ones; app passwords no longer work.", "Sin token solo se ven los repositorios públicos, con 60 peticiones por hora. Un API token de Atlassian o un token de acceso de solo lectura (repositorios y pull requests) trae los privados; las app passwords ya no sirven.")
	EntregaDMigGithubRepo       = t("As owner/repo or with the full address.", "Como dueño/repo o con la dirección completa.")
	EntregaDMigGithubToken      = idioma.Nuevo1[string]("Without a token, %s allows 60 requests per hour and the migration stops to wait each time they run out. For a private repository, or to go without waiting, create in GitHub (Settings, Developer settings) a fine-grained token for that repository only, with Issues, Pull requests, Contents and Discussions set to Read-only. Each issue’s state in Projects also needs the organization’s Projects permission (on a classic token, read:project).", "Sin token, %s deja 60 peticiones por hora y la migración se detiene a esperar cada vez que se agotan. Para un repositorio privado, o para ir sin esperas, crea en GitHub (Settings, Developer settings) un token de permisos finos solo para ese repositorio, con Issues, Pull requests, Contents y Discussions en Read-only. El estado de cada issue en Projects pide además el permiso Projects de la organización (en un token clásico, read:project).")
)

// ---------- migrar: el progreso ----------

var (
	EntregaDMigTitle           = idioma.Nuevo1[string]("Migration of %s", "Migración de %s")
	EntregaDMigNoRead          = t("Couldn’t read the migration", "No se pudo leer la migración")
	EntregaDMigResumed         = t("The migration continues where it left off.", "La migración sigue donde se quedó.")
	EntregaDMigCanceledNote    = t("Migration canceled. What was already brought over stays.", "Migración cancelada. Lo ya traído se queda.")
	EntregaDMigNew             = idioma.NuevoPlural("%s new", "%s new", "%s nuevo", "%s nuevos")
	EntregaDMigExisting        = idioma.NuevoPlural("%s already there", "%s already there", "%s ya estaba", "%s ya estaban")
	EntregaDMigUnlinked        = idioma.NuevoPlural("%s not linked", "%s not linked", "%s sin enlazar", "%s sin enlazar")
	EntregaDMigFailedCount     = idioma.NuevoPlural("%s failed", "%s failed", "%s falló", "%s fallaron")
	EntregaDMigStateDone       = t("Ready", "Lista")
	EntregaDMigStateFailed     = t("Failed", "Falló")
	EntregaDMigStateCanceled   = t("Canceled", "Cancelada")
	EntregaDMigStateQueued     = t("Queued", "En cola")
	EntregaDMigStateWaiting    = t("Waiting for the source", "Esperando al origen")
	EntregaDMigStateRunning    = t("In progress", "En curso")
	EntregaDMigBringPulls      = idioma.Nuevo1[string]("Bring the %s to a project that’s already on jighub.", "Trae a un proyecto que ya está en jighub sus %s.")
	EntregaDMigCodeNotServer   = t("The server doesn’t download the code: ", "El código no lo descarga el servidor: ")
	EntregaDMigUploadIt        = t("upload it from your computer", "súbelo desde tu computadora")
	EntregaDMigThenRest        = t(" and then migrate the rest to that project.", " y después migra lo demás a ese proyecto.")
	EntregaDMigNoCode          = t("The code isn’t brought over here.", "El código no se trae aquí.")
	EntregaDMigWhichToken      = t("Which token to create and what isn’t brought over.", "Qué token crear y qué no se trae.")
	EntregaDMigRepoOf          = idioma.Nuevo1[string]("%s repository", "Repositorio de %s")
	EntregaDMigServerOf        = idioma.Nuevo1[string]("%s server", "Servidor de %s")
	EntregaDMigAccessToken     = t("Access token", "Token de acceso")
	EntregaDMigExistingHint    = t("As organization/project. You need to be able to change its settings.", "Como organización/proyecto. Pide poder cambiar sus ajustes.")
	EntregaDMigWhat            = t("What to migrate", "Qué migrar")
	EntregaDMigClosedToo       = t("Closed issues too", "Issues cerrados también")
	EntregaDMigOpenOnly        = t("Without this, only open ones.", "Sin esto, solo los abiertos.")
	EntregaDMigRepeat          = t("Running the migration again doesn’t duplicate anything: what’s already there is skipped, and what changed at the source is updated.", "Repetir la migración no duplica nada: lo que ya está se salta, y lo que cambió en el origen se pone al día.")
	EntregaDMigMigrate         = t("Migrate", "Migrar")
	EntregaDMigExistingProject = t("Existing project", "Proyecto que ya existe")
	EntregaDMigFromSource      = t("From ", "Desde ")
	EntregaDMigCanClose        = t(". You can close this page: the migration keeps going on the server.", ". Puedes cerrar esta página: la migración sigue en el servidor.")
	EntregaDMigProgress        = t("Migration progress", "Avance de la migración")
	EntregaDMigProgressOf      = idioma.Nuevo1[string]("%s progress", "Avance de %s")
	EntregaDMigNotes           = idioma.NuevoPlural("%s note", "%s notes", "%s nota", "%s notas")
	EntregaDMigOpenProject     = t("Open the project", "Abrir el proyecto")
	EntregaDMigCancelIt        = t("Cancel migration", "Cancelar la migración")
	EntregaDMigNewToken        = t("New token", "Token nuevo")
	EntregaDMigNewTokenHint    = t("The previous one was deleted when it failed. With read permission on the repository and on whatever the error above asks for; it’s stored encrypted only while the migration lasts.", "El anterior se borró al fallar. Con permiso de lectura sobre el repositorio y sobre lo que pida el fallo de arriba; se guarda cifrado solo mientras dure la migración.")
	EntregaDMigResumeNote      = t("Resuming continues where it left off: what was already brought over is skipped and not duplicated.", "Reanudar sigue donde se quedó: lo ya traído se salta y no se duplica.")
	EntregaDMigResume          = t("Resume", "Reanudar")
	EntregaDMigStartAnother    = t("Start another", "Empezar otra")
	EntregaDMigUnlinkedTitle   = t("What didn’t come over or wasn’t linked", "Lo que no llegó o quedó sin enlazar")
	EntregaDMigUnlinkedIntro   = t("Each note says why. The source text is kept in case you want to move it by hand.", "Cada nota dice por qué. El texto de origen se guarda por si quieres pasarlo a mano.")
	EntregaDMigSeeNotes        = idioma.Nuevo1[int]("See the %d notes", "Ver las %d notas")
	EntregaDMigLog             = t("Log", "Bitácora")
	EntregaDMigStillAtOrigin   = t("What still points to the source", "Lo que sigue apuntando al origen")
	EntregaDMigNothingPoints   = t("No imported text points to the source anymore. The repository’s code and files aren’t checked here.", "Ningún texto importado apunta ya al origen. El código y los archivos del repositorio no se miran aquí.")
	EntregaDMigBreaks          = idioma.NuevoPlural("%s address will stop opening if you delete the old repository.", "%s addresses will stop opening if you delete the old repository.", "%s dirección deja de abrir si borras el repositorio viejo.", "%s direcciones dejan de abrir si borras el repositorio viejo.")
	EntregaDMigFirstOnes       = idioma.Nuevo1[int]("Here are the first %d, with files first.", "Aquí van las primeras %d, con los archivos delante.")
	EntregaDMigWhere           = t("Where", "Dónde")
	EntregaDMigSourceAddress   = t("Source address", "Dirección en el origen")
	EntregaDMigWhy             = t("Why", "Por qué")
	EntregaDMigMore            = t("There are more texts than the ones checked: there may be others.", "Hay más textos de los que se miran: puede haber otras.")
	EntregaDMigCodeNotChecked  = t("The contents of the code aren’t checked here.", "El contenido del código no se mira aquí.")
	EntregaDMigHintOpenPulls   = t("Open ones come in as proposals: nothing is merged or run.", "Los abiertos entran como propuestas: nada se une ni se ejecuta.")
	EntregaDMigBringAllOpen    = idioma.Nuevo1[string]("Bring the labels, milestones, issues, releases and %s to a project that’s already on jighub.", "Trae a un proyecto que ya está en jighub sus etiquetas, hitos, issues, versiones y %s.")
	EntregaDMigBeforeDelete    = t("What to do before deleting the old repository.", "Qué hacer antes de borrar el repositorio viejo.")
	EntregaDMigPiece           = t("Item", "Pieza")
	EntregaDMigWhatCol         = t("What", "Qué")
	EntregaDMigSourceText      = t("Source text", "Texto de origen")
)

// ---------- migrar: nombres de origen ----------

var (
	EntregaDMigGitea = t("Gitea or Forgejo", "Gitea o Forgejo")
)

// ---------- historia de una prueba ----------

var (
	EntregaDTestHistory         = t("Test history", "Historia de una prueba")
	EntregaDTest                = t("Test", "Prueba")
	EntregaDTestFailsNow        = t("failing now", "falla ahora")
	EntregaDTestFailsNowDetail  = t("Something open names it, or the newest run saw it fail.", "Hay algo abierto que la nombra, o la corrida más nueva la vio fallar.")
	EntregaDTestInStreak        = t("failed since the last green", "falló desde el último verde")
	EntregaDTestInStreakDetail  = t("The newest run doesn’t name it.", "La corrida más nueva no la nombra.")
	EntregaDTestNotRed          = t("nothing red names it", "nada rojo la nombra")
	EntregaDTestNotRedDetail    = t("jig remembers it from before.", "jig la recuerda de antes.")
	EntregaDTestNoData          = t("no data", "sin datos")
	EntregaDTestNoDataDetail    = t("Nothing jig keeps names it. That doesn’t mean it has never failed.", "Nada de lo que jig guarda la nombra. No quiere decir que no haya fallado nunca.")
	EntregaDTestSeveral         = t("Matches several tests", "Casa con varias pruebas")
	EntregaDTestSeveralNote     = t("This page puts them together. Pick one to see it on its own.", "Lo de esta página las junta. Elige una para verla sola.")
	EntregaDTestReverted        = t("Changes reverted because of it", "Cambios revertidos por ella")
	EntregaDTestRevertReport    = t("Revert report", "Informe de la reversión")
	EntregaDTestIncidents       = t("Incidents, suspicions and retries", "Incidentes, sospechas y reintentos")
	EntregaDTestOpen            = t("open", "abierto")
	EntregaDTestClosed          = t("closed", "cerrado")
	EntregaDTestIncident        = t("Incident #", "Incidente #")
	EntregaDTestPartlyBack      = t("partly back", "vuelve en parte")
	EntregaDTestNotReverted     = t("not reverted", "sin revertir")
	EntregaDTestSuspicion       = t("Suspicion about ", "Sospecha sobre ")
	EntregaDTestPassedRetry     = t("passed on retry", "pasó al repetir")
	EntregaDTestUnknowable      = t("What jig doesn’t let us know", "Lo que jig no deja saber")
	EntregaDTestData            = t("Test data", "Datos de la prueba")
	EntregaDTestLastFailed      = t("Last time it failed", "Última vez que falló")
	EntregaDTestNotRecorded     = t("not recorded", "no consta")
	EntregaDTestMayComeFrom     = t("May come from", "Puede venir desde")
	EntregaDTestFirstSeen       = t("first seen in", "vista primero en")
	EntregaDTestRedRuns         = t("Red runs since the last green", "Corridas rojas desde el último verde")
	EntregaDTestSawIt           = idioma.Nuevo2[int, int]("%d of %d saw it", "%d de %d la vieron")
	EntregaDTestPassingRetry    = idioma.Nuevo1[int]("%d passing on retry", "%d pasando al repetir")
	EntregaDTestCounts          = t("jig’s counts", "Cuentas de jig")
	EntregaDTestFailures        = idioma.NuevoPlural("%s failure", "%s failures", "%s fallo", "%s fallos")
	EntregaDTestRetries         = idioma.Nuevo2[int, int]("passed on retry %d · %d red in a row", "pasó al reintentar %d · rojas seguidas %d")
	EntregaDTestFile            = t("File", "Archivo")
	EntregaDTestWhoHasIt        = t("Who has it", "Quién la tiene")
	EntregaDTestClaimedIncident = t("claimed the incident", "tomó el incidente")
	EntregaDTestNobody          = t("nobody on record", "nadie que conste")
	EntregaDTestRepairBy        = idioma.Nuevo2[string, string]("repair %s: %s", "reparación %s: %s")
	EntregaDTestRepairFree      = idioma.Nuevo1[string]("repair %s: unclaimed", "reparación %s: sin tomar")
	EntregaDTestClaim           = t("Claim the incident", "Tomar el incidente")
	EntregaDCameBack            = idioma.Nuevo2[uint64, uint64]("reverted in @%d, but @%d brings part of it back", "se revirtió en @%d, pero @%d vuelve a traer parte")
	EntregaDLimitVerifyOff      = t("Verification is off: this is what was left from when it was on.", "La verificación está apagada: esto es lo que quedó de cuando estaba encendida.")
	EntregaDLimitNoCounts       = idioma.Nuevo1[int]("jig doesn’t give counts for this test: it delivers those of at most %d, in alphabetical order, and only of the ones that keep failing or have passed on retry.", "jig no da las cuentas de esta prueba: entrega las de %d como mucho, en orden alfabético, y solo de las que fallan seguidas o han pasado al reintentar.")
	EntregaDLimitRedRuns        = idioma.Nuevo2[int, int]("Of %d red runs since the last green, jig shows the tests of %d.", "De %d corridas rojas desde el último verde, jig deja ver las pruebas de %d.")
	EntregaDLimitRead           = idioma.Nuevo2[int, int]("The newest %d of %d runs were read and none passed: the streak may start earlier.", "Se leyeron las %d corridas más nuevas de %d y ninguna pasó: la racha puede empezar antes.")
	EntregaDLimitTotals         = t("For runs before the last green, jig doesn’t say which tests failed: stored runs only carry totals.", "De las corridas anteriores al último verde jig no dice qué pruebas fallaron: las corridas guardadas solo traen totales.")
	EntregaDLimitLast           = idioma.Nuevo1[int]("For reverts, closed incidents and retries, jig delivers the last %d.", "De reversiones, incidentes cerrados y reintentos jig entrega los últimos %d.")
)

// ---------- insignia de un entorno y versiones ----------

var (
	EntregaDBadgeNothingYet    = t("nothing yet", "nada todavía")
	EntregaDMilestoneNotClosed = t("The release was published, but the milestone wasn’t closed. Close it from Milestones.", "La versión se publicó, pero el hito no se cerró. Ciérralo desde Hitos.")
	EntregaDNoReleases         = t("We couldn’t read the releases", "No pudimos leer las versiones")
	EntregaDSeeMilestone       = idioma.Nuevo1[string]("See milestone %s", "Ver el hito %s")
	EntregaDCloseMilestone     = idioma.Nuevo1[string]("Close milestone “%s” on publish", "Cerrar el hito «%s» al publicar")
)

// ---------- paquetes: las pantallas ----------

var (
	EntregaDPkgNoLive         = t("no current versions", "sin versiones vigentes")
	EntregaDPkgInProject      = idioma.Nuevo1[string]("in %s", "en %s")
	EntregaDPkgIntro          = t("What this project publishes for others to install. A published version is never overwritten.", "Lo que este proyecto publica para que otros lo instalen. Una versión publicada no se sobrescribe.")
	EntregaDPkgAllOf          = idioma.Nuevo1[string]("All of %s", "Todos los de %s")
	EntregaDPkgPublishedList  = t("Published", "Publicados")
	EntregaDPkgNone           = t("No packages yet", "Todavía no hay paquetes")
	EntregaDPkgFirst          = t("Publish the first one with npm, cargo, twine, docker or curl, and a token with the publish packages scope.", "Publica el primero con npm, cargo, twine, docker o curl, y un token con el alcance de publicar paquetes.")
	EntregaDPkgPublish        = t("Publish", "Publicar")
	EntregaDPkgHowPublish     = t("How to publish", "Cómo publicar")
	EntregaDPkgHowWork        = t("How packages work", "Cómo funcionan los paquetes")
	EntregaDPkgOfVisible      = t("Those of the projects you can see.", "Los de los proyectos que puedes ver.")
	EntregaDPkgNoneVisible    = t("No packages to see", "No hay paquetes que ver")
	EntregaDPkgFromTab        = t("They’re published from each project’s Packages tab.", "Se publican desde la pestaña Paquetes de cada proyecto.")
	EntregaDPkgKind           = idioma.Nuevo2[string, string]("%s package, %s.", "Paquete de %s, %s.")
	EntregaDPkgVersion        = t("Version ", "Versión ")
	EntregaDPkgPublishedBy    = idioma.Nuevo1[string](", published by %s from", ", publicada por %s desde")
	EntregaDPkgTip            = t("(the tip when published; no other was declared)", "(la punta al publicar; no declaró otra)")
	EntregaDPkgAllWithdrawn   = t("All its versions are withdrawn.", "Todas sus versiones están retiradas.")
	EntregaDPkgInstall        = t("Install", "Instalar")
	EntregaDPkgVersions       = t("Versions", "Versiones")
	EntregaDPkgWithdrawn      = t("withdrawn", "retirada")
	EntregaDPkgInTrash        = t("in the trash", "en la papelera")
	EntregaDPkgWithdrawnBy    = idioma.Nuevo1[string]("withdrawn by %s", "la retiró %s")
	EntregaDPkgConfirmRetract = idioma.Nuevo1[string]("Withdraw %s? Its file is deleted and the number can’t be used again.", "¿Retirar %s? Se borra su archivo y el número no se puede volver a usar.")
	EntregaDPkgRetract        = idioma.Nuevo1[string]("Withdraw %s", "Retirar %s")
	EntregaDPkgOld            = t("Old versions", "Versiones viejas")
	EntregaDPkgKeepOnly       = t("Keep only the latest", "Conservar solo las últimas")
	EntregaDPkgKeepHelp       = t("Empty: all are kept. On saving, the extra ones are deleted for good. The extra ones at publish time go to the project’s trash, where they can be restored. Tagged ones aren’t touched.", "Vacío: se conservan todas. Al guardar, las que sobren se borran para siempre. Las que sobren al publicar van a la papelera del proyecto, de donde se restauran. Las que tienen etiqueta no se tocan.")
	EntregaDPkgConfirmKeep    = t("Extra versions are deleted for good now. Save?", "Las versiones que sobren ahora se borran para siempre. ¿Guardar?")
	EntregaDNoDownloads       = t("no downloads", "sin descargas")
	EntregaDDownloads         = idioma.NuevoPlural("%s download", "%s downloads", "%s descarga", "%s descargas")
)
