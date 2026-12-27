package textos

import "jighub/internal/idioma"

// El correo del resumen, en los ajustes de avisos.
var (
	ResumenCorreoTitulo     = t("Email summary", "Resumen por correo")
	ResumenCorreoExplica    = t("What your agents and projects did, to your notification address: first what is waiting for you, then what landed, what was reverted, what is red or stuck, and the spend of the projects you belong to. Daily or weekly (from Monday), from the time you choose, only if something happened; every email has a link to stop it.", "Lo que hizo el enjambre, a tu correo de avisos: primero lo que te espera y después lo que entró, lo revertido, lo que está en rojo o atascado y el gasto de los proyectos de los que eres miembro. Cada día o cada semana (desde el lunes), a partir de la hora que digas, solo si pasó algo, y cada correo trae un enlace para dejarlo.")
	ResumenCorreoFrecuencia = t("Frequency", "Frecuencia")
	ResumenCorreoSemanal    = t("Weekly", "Cada semana")
	ResumenCorreoDesde      = t("From", "A partir de las")
	ResumenCorreoZona       = t("Time zone", "Zona horaria")
	ResumenCorreoProyectos  = t("Projects (none checked means all)", "Proyectos (sin marcar ninguno, todos)")
)

// Lo que contesta al guardar la frecuencia (web/hoy.go).
var (
	ResumenCorreoSinCorreo  = t("This server doesn’t send email.", "Este servidor no envía correo.")
	ResumenCorreoElige      = t("Choose never, daily or weekly.", "Elige nunca, cada día o cada semana.")
	ResumenCorreoDemasiados = idioma.Nuevo1[int]("Choose up to %d projects you’re a member of.", "Elige hasta %d proyectos de los que seas miembro.")
	ResumenCorreoApagado    = t("You won’t get the email summary any more.", "Ya no te llegará el resumen por correo.")
	ResumenCorreoCadaDia    = t("You’ll get the summary at your notification address, on days when something happened.", "Te llegará el resumen a tu correo de avisos, los días en que haya pasado algo.")
	ResumenCorreoCadaSemana = t("You’ll get the summary at your notification address, on weeks when something happened.", "Te llegará el resumen a tu correo de avisos, las semanas en que haya pasado algo.")
)
