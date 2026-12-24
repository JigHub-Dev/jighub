package vbase

// Lo que se le dice a quien entró y no ve lo que esperaba. Solo habla de su propia cuenta: nunca de si algo ajeno existe.

// OtherAccount es la salida para quien entró con la cuenta que no era.
const OtherAccount = "Si no es la cuenta que esperabas, elige «Salir» en el menú de tu cuenta y entra con la otra."

// SignedInAs dice con qué cuenta se entró y cómo cambiar.
func SignedInAs(handle string) string { return "Entraste como @" + handle + ". " + OtherAccount }

// NoOrgTitle y NoOrgHint son de quien no está en ninguna organización y no puede crear una.
func NoOrgTitle(handle string) string {
	return "Tu cuenta @" + handle + " no está en ninguna organización"
}

const NoOrgHint = "Pide una invitación, o acceso a un proyecto, a quien administra la organización donde esperabas entrar. Si ya te invitaron, abre el enlace y pulsa Aceptar. " + OtherAccount

// NoPlaceToCreate es el texto de quien no es mantenedor en ninguna organización. Solo se ofrece crear una a quien puede.
func NoPlaceToCreate(handle string, canCreateOrg bool) string {
	const lead = "Un proyecto vive en una organización donde seas mantenedor. "
	if canCreateOrg {
		return lead + "Crea la tuya o pide que te hagan mantenedor de una."
	}
	return lead + "Aquí las organizaciones las crea quien administra la instalación: pide que te hagan mantenedor de una. " + SignedInAs(handle)
}
