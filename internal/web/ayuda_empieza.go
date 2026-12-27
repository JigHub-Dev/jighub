package web

import (
	"fmt"
	"strings"

	"jighub/internal/auth"
	"jighub/internal/config"
	"jighub/internal/onboarding"
	"jighub/internal/terminalid"
)

// La ayuda está solo en español, así que lo que entra en sus huecos también (por eso las marcas «idioma: no»).
//
// helpStart son los huecos de «Empieza aquí» (ayuda/empieza-aqui.md), como pares hueco y texto: cómo se crea la cuenta y el
// proyecto en esta instalación, las órdenes con sus direcciones y el espacio que da. Los topes de la subida son {{topes}}.
func helpStart(cfg config.Config) []string {
	remote := cfg.JigdRemoteURL()
	steps := onboarding.RemoteSteps(cfg.BaseURL, remote, "/mi-usuario/mi-proyecto", "mi-usuario.mi-proyecto")
	return []string{
		"{{cuenta}}", helpAccount(cfg),
		"{{crear}}", helpNewProject(cfg),
		"{{instalar}}", steps[0].Command,
		"{{ruta}}", steps[1].Command,
		"{{entrar}}", steps[2].Command,
		"{{clonar}}", steps[3].Command,
		"{{orden_carpeta}}", steps[4].Command,
		"{{orden_ensayo}}", onboarding.PushSteps(remote, "mi-usuario.mi-proyecto")[0].Command,
		"{{orden_push}}", onboarding.PushSteps(remote, "mi-usuario.mi-proyecto")[1].Command,
		"{{orden_subir}}", onboarding.UploadStep(remote, "mi-usuario.mi-proyecto").Command,
		"{{actualizar}}", steps[0].Command + " -s -- --update",
		"{{sitio}}", strings.TrimRight(cfg.BaseURL, "/"),
		"{{pruebas}}", testsElsewhere,
		"{{espacio}}", helpSpace(cfg.OwnerStorageMB),
		"{{atajo_jh}}", helpJH(cfg),
	}
}

// helpJH es el camino corto con jh, solo donde la instalación lo reparte (JIGHUB_JH, jh.go).
func helpJH(cfg config.Config) string {
	if jhDir() == "" {
		return ""
	}
	site, jh := strings.TrimRight(cfg.BaseURL, "/"), terminalid.Nombre
	return "## Con " + jh + ", en menos pasos\n\n" + // idioma: no
		"Con el programa de terminal `" + jh + "` no hace falta crear el proyecto en la web: los pasos 2 y 4 son una orden. " + // idioma: no
		"Instálalo y entra, además de jig (paso 3):\n\n" + // idioma: no
		"```sh\ncurl -fsSL " + site + "/jh/install.sh | sh\n" + jh + " entrar " + site + "\n```\n\n" +
		"Al aprobar en el navegador, marca **Todos los que puedes ver** y **Crear proyectos nuevos vacíos**: sin las dos, `" + jh + "` no puede crear el proyecto. " + // idioma: no
		"Si al escribir `" + jh + "` sale `command not found`, el instalador dejó escrita la línea que falta. Después, desde la carpeta de tu proyecto:\n\n" + // idioma: no
		"```sh\n" + jh + " subir .\n```\n\n" +
		"Crea un proyecto privado con el nombre de la carpeta. Con Git, sube la historia de la rama principal (para otra, `--rama`) y dice cómo seguir. " + // idioma: no
		"Sin Git, la primera vez enseña qué va a subir y se repite con `--confirmar` y el id que da. " + // idioma: no
		"Para invitar, `" + jh + " enlace crear mi-usuario/mi-proyecto contributor`; para un agente, `" + jh + " agente conectar`." // idioma: no
}

// helpAccount solo nombra las formas de crear cuenta que la instalación tiene encendidas.
func helpAccount(cfg config.Config) string {
	var providers []string
	if cfg.GitHub.Enabled() {
		providers = append(providers, "GitHub")
	}
	if cfg.Google.Enabled() {
		providers = append(providers, "Google")
	}
	const link = "El enlace vale una vez y vence a los 7 días." // idioma: no
	switch cfg.Signup {
	case auth.SignupClosed:
		return "Esta instalación no admite cuentas nuevas. Si ya tienes una, [entra](/entrar) y sigue en el paso 2." // idioma: no
	case auth.SignupOpen:
	default:
		with := "crea tu cuenta como te lo pida la página" // idioma: no
		if len(providers) > 0 {
			with = "pulsa **Continuar con " + providers[0] + "** o crea tu cuenta como te lo pida la página" // idioma: no
		}
		return "Aquí las cuentas nuevas son con invitación. Abre el enlace que te mandaron y " + with + ". " + // idioma: no
			"Al volver, pulsa **Aceptar**: crear la cuenta no acepta la invitación. " + link // idioma: no
	}
	var out []string
	if len(providers) > 0 {
		p := providers[0]
		text := "Abre [Crear cuenta](/registro), pulsa **Continuar con " + p + "** y después **Seguir con " + p + "**. " + // idioma: no
			"Autoriza en " + p + " y vuelves con la cuenta hecha. Tu nombre de usuario sale del que tienes allí." // idioma: no
		if len(providers) > 1 {
			text += " Con " + providers[1] + " es igual." // idioma: no
		}
		out = append(out, text)
	}
	if cfg.SMTP {
		start := "Abre [Crear cuenta](/registro), escribe tu correo" // idioma: no
		if len(providers) > 0 {
			start = "También puedes usar tu correo: en esa misma página escríbelo" // idioma: no
		}
		out = append(out, start+", pulsa **Mandarme un código** y copia el código. Elige tu usuario y pulsa **Crear cuenta con passkey**. "+ // idioma: no
			"La passkey es la huella, la cara o el PIN de tu equipo. No hay contraseña.") // idioma: no
	}
	if len(out) == 0 {
		return "Pide un enlace de invitación a quien administra esta instalación y ábrelo. " + link // idioma: no
	}
	out = append(out, "¿Te mandaron un enlace de invitación? Ábrelo primero, crea la cuenta desde esa página y pulsa **Aceptar**. "+link) // idioma: no
	return strings.Join(out, "\n\n")
}

// helpNewProject son los pasos de «Nuevo proyecto»: quién puede crear y a nombre de quién depende de la instalación.
func helpNewProject(cfg config.Config) string {
	if cfg.ProjectCreation == "admin" {
		return "En esta instalación los proyectos los crea quien la administra. Pídele uno sin archivos, para subir tu proyecto, en el que puedas entrar cambios." // idioma: no
	}
	owner := "En **Dueño** deja tu nombre. Las organizaciones son para trabajar en equipo." // idioma: no
	if !cfg.OpenOrgs {
		owner = "En **Dueño** elige la organización que te invitó. Para crear un proyecto hay que ser mantenedor de ella." // idioma: no
	}
	return "1. Abre [Nuevo proyecto](/nuevo).\n" +
		"2. Deja marcada **Voy a subir un repositorio que ya tengo**.\n" + // idioma: no
		"3. " + owner + "\n" +
		"4. Escribe el nombre, elige quién puede leerlo y pulsa **Crear proyecto**.\n\n" + // idioma: no
		"¿No tienes nada que subir? Desmarca la casilla para empezar un proyecto nuevo y salta el paso 4 de esta guía." // idioma: no
}

// helpSpace es el espacio por persona de la instalación (JIGHUB_OWNER_STORAGE_MB); sin tope no se dice nada.
func helpSpace(mb int64) string {
	if mb <= 0 {
		return ""
	}
	size := fmt.Sprintf("%d MB", mb)
	if mb%1024 == 0 {
		size = fmt.Sprintf("%d GB", mb/1024)
	}
	return "Tienes " + size + " en total, sumando tu espacio personal y tus organizaciones gratis." // idioma: no
}
