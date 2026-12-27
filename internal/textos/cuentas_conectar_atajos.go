package textos

import "jighub/internal/idioma"

// Los atajos de /dispositivo para quien viene a proponer un cambio con el programa de terminal (grupo CuentasConectar).
var (
	CuentasConectarAtajoTitulo      = t("Coming to propose a change?", "¿Vienes a proponer un cambio?")
	CuentasConectarAtajoAyuda       = t("A button ticks what you need below. Nothing is approved until you press Approve, and you can untick anything.", "Un botón marca abajo lo que hace falta. No se aprueba nada hasta que pulses Aprobar y puedes desmarcar lo que quieras.")
	CuentasConectarAtajoProyecto    = t("Project", "Proyecto")
	CuentasConectarAtajoEjemplo     = t("organization/name", "organización/nombre")
	CuentasConectarAtajoNoEsta      = idioma.Nuevo1[string]("You can’t see any project called “%s”. Write it as organization/name, or tick it in the list.", "No ves ningún proyecto llamado «%s». Escríbelo como organización/nombre o márcalo en la lista.")
	CuentasConectarAtajoProponer    = t("To propose changes", "Para proponer cambios")
	CuentasConectarAtajoDerivar     = t("To propose from a fork", "Para proponer desde un derivado")
	CuentasConectarAtajoMarcado     = t("Ticked: “Comment and open issues” and “Open proposals and upload versions”. Check that the project is ticked and press Approve.", "Marcado: «Comentar y abrir issues» y «Abrir propuestas y subir versiones». Comprueba que está marcado el proyecto y pulsa Aprobar.")
	CuentasConectarAtajoMarcadoDeri = t("Ticked: “All you can see”, “Comment and open issues”, “Open proposals and upload versions” and “Create new empty projects”. “Land on the trunk” stays unticked: you land your fork’s changes with jig. To do that with jh instead, tick it yourself: it also works wherever else you can already land. Then press Approve.", "Marcado: «Todos los que puedes ver», «Comentar y abrir issues», «Abrir propuestas y subir versiones» y «Crear proyectos nuevos vacíos». «Entrar al tronco» queda sin marcar: los cambios de tu derivado se entran con jig. Si prefieres hacerlo con jh, márcalo tú: valdrá también en los demás proyectos donde ya puedas entrar. Después pulsa Aprobar.")
)
