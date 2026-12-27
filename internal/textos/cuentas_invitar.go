package textos

import "jighub/internal/idioma"

// Lo que ve quien invita: qué caducó, cómo repetirlo y qué tiene que hacer la otra persona.
var (
	CuentasInvitarCaducado       = t("Expired", "Caducado")
	CuentasInvitarCaduco         = idioma.Nuevo1[string]("Expired on %s", "Caducó el %s")
	CuentasInvitarOtraVez        = t("Invite again", "Volver a invitar")
	CuentasInvitarEnlaceNuevo    = t("New link", "Enlace nuevo")
	CuentasInvitarEnlaceNuevoQue = t("A link can’t be shown twice. “New link” cancels that one and shows another with the same role, term and remaining uses.", "Un enlace no se puede volver a ver. «Enlace nuevo» anula ese y enseña otro con el mismo rol, plazo y usos que quedaban.")
	CuentasInvitarSeAcepta       = idioma.Nuevo1[string]("They accept it at %s", "Se acepta en %s")
	CuentasInvitarPasaSinCorreo  = idioma.Nuevo1[string]("No email is sent from here: tell them, and pass them %s", "Aquí no se envía correo: avisa tú y pasa esta dirección: %s")
	CuentasInvitarAgente         = idioma.Nuevo2[string, string]("You invited @%s: it’s an agent, so @%s, who is responsible for it, has to accept.", "Invitaste a @%s: es un agente y tiene que aceptarla @%s, que responde por él.")
)
