package web

import (
	"fmt"
	"strings"

	"jighub/internal/auth"
	"jighub/internal/config"
	"jighub/internal/idioma"
	"jighub/internal/onboarding"
	"jighub/internal/terminalid"
)

// La ayuda está solo en español, así que lo que entra en sus huecos también (por eso las marcas «idioma: no»).
//
// helpStart son los huecos de «Empieza aquí» (ayuda/empieza-aqui.md), como pares hueco y texto: cómo se crea la cuenta y el
// proyecto en esta instalación, las órdenes con sus direcciones y el espacio que da. Los topes de la subida son {{topes}}.
func helpStart(cfg config.Config, lang idioma.Lengua) []string {
	remote := cfg.JigdRemoteURL()
	page := helpText(lang, "/mi-usuario/mi-proyecto", "/my-user/my-project") // idioma: no
	name := helpText(lang, "mi-usuario.mi-proyecto", "my-user.my-project")   // idioma: no
	steps := onboarding.RemoteStepsIn(helpCtx(lang), cfg.BaseURL, remote, page, name)
	return []string{
		"{{cuenta}}", helpAccount(cfg, lang),
		"{{crear}}", helpNewProject(cfg, lang),
		"{{instalar}}", steps[0].Command,
		"{{ruta}}", steps[1].Command,
		"{{entrar}}", steps[2].Command,
		"{{clonar}}", steps[3].Command,
		"{{orden_carpeta}}", steps[4].Command,
		"{{orden_ensayo}}", onboarding.PushSteps(remote, name)[0].Command,
		"{{orden_push}}", onboarding.PushSteps(remote, name)[1].Command,
		"{{orden_subir}}", onboarding.UploadStep(remote, name).Command,
		"{{actualizar}}", steps[0].Command + " -s -- --update",
		"{{sitio}}", strings.TrimRight(cfg.BaseURL, "/"),
		"{{pruebas}}", helpTestsElsewhere(lang),
		"{{espacio}}", helpSpace(cfg.OwnerStorageMB, lang),
		"{{atajo_jh}}", helpJH(cfg, lang),
	}
}

// helpJH es el camino corto con jh, solo donde la instalación lo reparte (JIGHUB_JH, jh.go).
func helpJH(cfg config.Config, lang idioma.Lengua) string {
	if jhDir() == "" {
		return ""
	}
	site, jh := strings.TrimRight(cfg.BaseURL, "/"), terminalid.Nombre
	if lang == idioma.EN {
		return "## With " + jh + ", in fewer steps\n\n" +
			"With the terminal program `" + jh + "` you don't need to create the project on the web: steps 2 and 4 are one command. " +
			"Install it and sign in, as well as jig (step 3):\n\n" +
			"```sh\ncurl -fsSL " + site + "/jh/install.sh | sh\n" + jh + " entrar " + site + "\n```\n\n" +
			"When you approve in the browser, check **All you can see** and **Create new empty projects**: without both, `" + jh + "` cannot create the project. " +
			"If typing `" + jh + "` says `command not found`, the installer wrote out the missing line. Then, from your project's folder:\n\n" +
			"```sh\n" + jh + " subir .\n```\n\n" +
			"It creates a private project named after the folder. With Git, it uploads the history of the main branch (for another one, `--rama`) and says how to go on. " +
			"Without Git, the first time it shows what it is going to upload, and you repeat it with `--confirmar` and the id it gives. " +
			"To invite someone, `" + jh + " enlace crear my-user/my-project contributor`, which also needs **Create and cancel invitation links to projects** ticked (run `" + jh + " entrar " + site + "` again if you did not); for an agent, `" + jh + " agente conectar`."
	}
	return "## Con " + jh + ", en menos pasos\n\n" + // idioma: no
		"Con el programa de terminal `" + jh + "` no hace falta crear el proyecto en la web: los pasos 2 y 4 son una orden. " + // idioma: no
		"Instálalo y entra, además de jig (paso 3):\n\n" + // idioma: no
		"```sh\ncurl -fsSL " + site + "/jh/install.sh | sh\n" + jh + " entrar " + site + "\n```\n\n" +
		"Al aprobar en el navegador, marca **Todos los que puedes ver** y **Crear proyectos nuevos vacíos**: sin las dos, `" + jh + "` no puede crear el proyecto. " + // idioma: no
		"Si al escribir `" + jh + "` sale `command not found`, el instalador dejó escrita la línea que falta. Después, desde la carpeta de tu proyecto:\n\n" + // idioma: no
		"```sh\n" + jh + " subir .\n```\n\n" +
		"Crea un proyecto privado con el nombre de la carpeta. Con Git, sube la historia de la rama principal (para otra, `--rama`) y dice cómo seguir. " + // idioma: no
		"Sin Git, la primera vez enseña qué va a subir y se repite con `--confirmar` y el id que da. " + // idioma: no
		"Para invitar, `" + jh + " enlace crear mi-usuario/mi-proyecto contributor`, que pide marcar además **Crear y anular enlaces de invitación a proyectos** (si no lo marcaste, repite `" + jh + " entrar " + site + "`); para un agente, `" + jh + " agente conectar`." // idioma: no
}

// helpAccount solo nombra las formas de crear cuenta que la instalación tiene encendidas.
func helpAccount(cfg config.Config, lang idioma.Lengua) string {
	var providers []string
	if cfg.GitHub.Enabled() {
		providers = append(providers, "GitHub")
	}
	if cfg.Google.Enabled() {
		providers = append(providers, "Google")
	}
	link := helpText(lang, "El enlace vale una vez y vence a los 7 días.", "The link works once and expires after 7 days.") // idioma: no
	switch cfg.Signup {
	case auth.SignupClosed:
		return helpText(lang, "Esta instalación no admite cuentas nuevas. Si ya tienes una, [entra](/entrar) y sigue en el paso 2.", // idioma: no
			"This installation takes no new accounts. If you already have one, [sign in](/entrar) and go on to step 2.")
	case auth.SignupOpen:
	default:
		with := helpText(lang, "crea tu cuenta como te lo pida la página", "create your account the way the page asks") // idioma: no
		if len(providers) > 0 {
			with = helpText(lang, "pulsa **Continuar con "+providers[0]+"** o ", "press **Continue with "+providers[0]+"** or ") + with // idioma: no
		}
		return helpText(lang, "Aquí las cuentas nuevas son con invitación. Abre el enlace que te mandaron y ", "New accounts here are by invitation. Open the link you were sent and ") + // idioma: no
			with + ". " + helpText(lang, "Al volver, pulsa **Aceptar**: crear la cuenta no acepta la invitación. ", "When you come back, press **Accept**: creating the account does not accept the invitation. ") + link // idioma: no
	}
	var out []string
	if len(providers) > 0 {
		p := providers[0]
		text := helpText(lang, "Abre [Crear cuenta](/registro), pulsa **Continuar con "+p+"** y después **Seguir con "+p+"**. "+ // idioma: no
			"Autoriza en "+p+" y vuelves con la cuenta hecha. Tu nombre de usuario sale del que tienes allí.", // idioma: no
			"Open [Create account](/registro), press **Continue with "+p+"** and then **Continue with "+p+"** again. "+
				"Authorize on "+p+" and you come back with the account made. Your username comes from the one you have there.")
		if len(providers) > 1 {
			text += helpText(lang, " Con "+providers[1]+" es igual.", " With "+providers[1]+" it works the same.") // idioma: no
		}
		out = append(out, text)
	}
	if cfg.SMTP {
		start := helpText(lang, "Abre [Crear cuenta](/registro), escribe tu correo", "Open [Create account](/registro), type your email") // idioma: no
		if len(providers) > 0 {
			start = helpText(lang, "También puedes usar tu correo: en esa misma página escríbelo", "You can also use your email: type it on that same page") // idioma: no
		}
		out = append(out, start+helpText(lang, ", pulsa **Mandarme un código** y copia el código. Elige tu usuario y pulsa **Crear cuenta con passkey**. "+ // idioma: no
			"La passkey es la huella, la cara o el PIN de tu equipo. No hay contraseña.", // idioma: no
			", press **Send me a code** and copy the code. Choose your username and press **Create account with passkey**. "+
				"The passkey is your device's fingerprint, face or PIN. There is no password."))
	}
	if len(out) == 0 {
		return helpText(lang, "Pide un enlace de invitación a quien administra esta instalación y ábrelo. ", "Ask whoever runs this installation for an invitation link and open it. ") + link // idioma: no
	}
	out = append(out, helpText(lang, "¿Te mandaron un enlace de invitación? Ábrelo primero, crea la cuenta desde esa página y pulsa **Aceptar**. ", // idioma: no
		"Were you sent an invitation link? Open it first, create the account from that page and press **Accept**. ")+link)
	return strings.Join(out, "\n\n")
}

// helpNewProject son los pasos de «Nuevo proyecto»: quién puede crear y a nombre de quién depende de la instalación.
func helpNewProject(cfg config.Config, lang idioma.Lengua) string {
	if cfg.ProjectCreation == "admin" {
		return helpText(lang, "En esta instalación los proyectos los crea quien la administra. Pídele uno sin archivos, para subir tu proyecto, en el que puedas entrar cambios.", // idioma: no
			"On this installation, projects are created by whoever runs it. Ask them for one with no files, so you can upload your project, where you can land changes.")
	}
	owner := helpText(lang, "En **Dueño** deja tu nombre. Las organizaciones son para trabajar en equipo.", // idioma: no
		"Under **Owner**, leave your own name. Organizations are for working as a team.")
	if !cfg.OpenOrgs {
		owner = helpText(lang, "En **Dueño** elige la organización que te invitó. Para crear un proyecto hay que ser mantenedor de ella.", // idioma: no
			"Under **Owner**, choose the organization that invited you. You must be a maintainer of it to create a project.")
	}
	return helpText(lang, "1. Abre [Nuevo proyecto](/nuevo).\n"+
		"2. Deja marcada **Voy a subir un repositorio que ya tengo**.\n"+ // idioma: no
		"3. "+owner+"\n"+
		"4. Escribe el nombre, elige quién puede leerlo y pulsa **Crear proyecto**.\n\n"+ // idioma: no
		"¿No tienes nada que subir? Desmarca la casilla para empezar un proyecto nuevo y salta el paso 4 de esta guía.", // idioma: no
		"1. Open [New project](/nuevo).\n"+
			"2. Leave **I'll upload a repository I already have** checked.\n"+
			"3. "+owner+"\n"+
			"4. Type the name, choose who can read it and press **Create project**.\n\n"+
			"Nothing to upload? Uncheck the box to start a new project and skip step 4 of this guide.")
}

// helpSpace es el espacio por persona de la instalación (JIGHUB_OWNER_STORAGE_MB); sin tope no se dice nada.
func helpSpace(mb int64, lang idioma.Lengua) string {
	if mb <= 0 {
		return ""
	}
	size := fmt.Sprintf("%d MB", mb)
	if mb%1024 == 0 {
		size = fmt.Sprintf("%d GB", mb/1024)
	}
	return helpText(lang, "Tienes "+size+" en total, sumando tu espacio personal y tus organizaciones gratis.", // idioma: no
		"You have "+size+" in total, adding up your personal space and your free organizations.")
}
