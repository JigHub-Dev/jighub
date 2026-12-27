package textos

import "jighub/internal/idioma"

// Qué ocupa un dueño que llegó a su tope de espacio, y cómo bajar cada cosa (internal/quota/reparto.go).
var (
	EspacioQueOcupa         = idioma.Nuevo1[string]("What takes up space: %s.", "Qué lo ocupa: %s.")
	EspacioClaseCodigo      = idioma.Nuevo1[string]("code and history %s (only deleting the project lowers it, and the copy kept of it counts until it expires)", "código e historial %s (solo baja al borrar el proyecto, y la copia que se guarda de él cuenta hasta que caduca)")
	EspacioClaseCopiaGit    = idioma.Nuevo1[string]("copy for git clone %s (only goes away by deleting the project)", "copia para git clone %s (solo se va al borrar el proyecto)")
	EspacioClaseRepos       = idioma.Nuevo1[string]("code, history and copy for git clone %s (only deleting the project lowers it)", "código, historial y copia para git clone %s (solo baja al borrar el proyecto)")
	EspacioClaseSubidas     = idioma.Nuevo1[string]("uploads that haven’t landed %s (the server removes them in a later cleanup)", "subidas sin entrar %s (el servidor las quita en una limpieza posterior)")
	EspacioClaseArchivos    = idioma.Nuevo1[string]("release attachments and packages %s (delete attachments or remove package versions; what an agent removed stays in the project’s trash until a person purges it)", "adjuntos de versiones y paquetes %s (borra adjuntos o retira versiones de paquetes; lo que quitó un agente sigue en la papelera del proyecto hasta que una persona lo elimine)")
	EspacioClasePropuestas  = idioma.Nuevo1[string]("proposal contents %s (delete the copy of your closed or merged ones in Settings → Your work → Storage)", "contenido de propuestas %s (borra la copia de tus propuestas cerradas o unidas en Ajustes → Tu trabajo → Espacio)")
	EspacioClaseEjecuciones = idioma.Nuevo1[string]("task runs %s (delete old ones in the project’s settings, under Storage)", "ejecuciones de tareas %s (borra las antiguas en los ajustes del proyecto, en Espacio)")
	EspacioClaseCopias      = idioma.Nuevo1[string]("copies of deleted projects %s (they expire on their own)", "copias de proyectos borrados %s (caducan solas)")
	EspacioClaseResto       = idioma.Nuevo1[string]("everything else %s (conversation, images, covers and checks)", "lo demás %s (conversación, imágenes, portadas y comprobaciones)")
	EspacioSigueAbierto     = t("See it in Settings → Your work → Storage. You can still read, clone, download and delete; nothing is deleted on its own.", "Se ve en Ajustes → Tu trabajo → Espacio. Se puede seguir leyendo, clonando, descargando y borrando; nada se borra solo.")
	EspacioNoQueda          = idioma.Nuevo3[string, string, string]("Out of space: this project’s owner already uses %s of %s%s.", "No queda espacio: el dueño de este proyecto ya ocupa %s de %s%s.")
	EspacioComoBajarlo      = t("What takes up space and how to lower it", "Qué ocupa y cómo bajarlo")
	EspacioCopiaGitSeLibera = t("Only goes away by deleting the project", "Solo se va al borrar el proyecto")
)
