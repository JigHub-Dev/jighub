package vbase

import "jighub/internal/idioma"

// Lo que el buscador de ajustes de una organización conoce. Cada ancla es el id de la sección en su página.

// indiceOrg es lo que ve cualquier miembro y, con soloDueno, lo que solo ve el dueño.
var indiceOrg = []ajEntrada{
	{pagina: "miembros", ancla: "", titulo: idioma.Nuevo("Leave the organization", "Salir de la organización"), mas: "dejar abandonar quit"},
	{pagina: "miembros", ancla: "", titulo: idioma.Nuevo("Download the member list (CSV)", "Descargar la lista de miembros (CSV)"), mas: "exportar export"},
	{pagina: "equipos", ancla: "", titulo: idioma.Nuevo("Ask to join a team or leave it", "Pedir entrar en un equipo o salir de él"), mas: "unirse join"},
	{pagina: "cargos", ancla: "cg-t", titulo: idioma.Nuevo("Who has a duty", "Quién tiene cargo"), mas: "seguridad facturacion security billing duties cargos"},
	{pagina: "facturacion", ancla: "uso-t", titulo: idioma.Nuevo("Current plan and usage", "Plan actual y uso"), mas: "cuota limites quota limits consumo"},

	{pagina: "proyectos", ancla: "", titulo: idioma.Nuevo("Download the organization’s data", "Descargar los datos de la organización"), mas: "exportar export backup json", soloDueno: true},

	{pagina: "presentacion", ancla: "qh-t", titulo: idioma.Nuevo("Visible name, description, website and contact", "Nombre visible, descripción, sitio y contacto"), mas: "lugar location correo email enlaces links perfil profile", soloDueno: true},
	{pagina: "presentacion", ancla: "pr-t", titulo: idioma.Nuevo("Organization README", "README de la organización"), mas: "portada pagina publica about", soloDueno: true},
	{pagina: "presentacion", ancla: "fi-t", titulo: idioma.Nuevo("Pinned projects", "Proyectos fijados"), mas: "pin destacados fijar", soloDueno: true},
	{pagina: "presentacion", ancla: "img-t", titulo: idioma.Nuevo("Organization image", "Imagen de la organización"), mas: "logo avatar foto picture", soloDueno: true},
	{pagina: "presentacion", ancla: "odc-t", titulo: idioma.Nuevo("Organization discussions", "Discusiones de la organización"), mas: "foro forum proyecto", soloDueno: true},
	{pagina: "presentacion", ancla: "avo-t", titulo: idioma.Nuevo("Notice for members", "Aviso para los miembros"), mas: "anuncio banner announcement", soloDueno: true},

	{pagina: "proyectos-nuevos", ancla: "pn-t", titulo: idioma.Nuevo("Visibility and sections of new projects", "Visibilidad y secciones de los proyectos nuevos"), mas: "defecto default public private publico privado issues wiki discusiones discussions", soloDueno: true},
	{pagina: "proyectos-nuevos", ancla: "pn-etiquetas", titulo: idioma.Nuevo("Issue labels of new projects", "Etiquetas de issue de los proyectos nuevos"), mas: "defecto default labels", soloDueno: true},
	{pagina: "tipos", ancla: "", titulo: idioma.Nuevo("Create, change or delete issue types", "Crear, cambiar o borrar tipos de issue"), mas: "bug tarea task color types", soloDueno: true},
	{pagina: "propiedades", ancla: "nueva-t", titulo: idioma.Nuevo("Create a project property", "Crear una propiedad de proyecto"), mas: "campo field metadata metadatos obligatoria required", soloDueno: true},
	{pagina: "moderacion", ancla: "li-t", titulo: idioma.Nuevo("Interaction limit", "Límite de interacción"), mas: "spam restringir restrict comentar comment", soloDueno: true},
	{pagina: "moderacion", ancla: "opc-t", titulo: idioma.Nuevo("Hold the first contribution", "Retener la primera contribución"), mas: "primera first contribution spam revisar review", soloDueno: true},
	{pagina: "moderacion", ancla: "ot-t", titulo: idioma.Nuevo("How many things can be open at once", "Cuántas cosas pueden estar abiertas a la vez"), mas: "topes limits issues propuestas proposals spam", soloDueno: true},
	{pagina: "moderacion", ancla: "ob-t", titulo: idioma.Nuevo("Block or unblock an account", "Bloquear o desbloquear una cuenta"), mas: "ban vetar spam", soloDueno: true},

	{pagina: "miembros", ancla: "", titulo: idioma.Nuevo("Change a member’s role", "Cambiar el rol de un miembro"), mas: "dueño mantenedor owner maintainer permisos admin", soloDueno: true},
	{pagina: "miembros", ancla: "", titulo: idioma.Nuevo("Remove a member or make them an outside collaborator", "Quitar a un miembro o hacerlo externo"), mas: "expulsar echar remove kick veto vetar", soloDueno: true},
	{pagina: "miembros", ancla: "add-t", titulo: idioma.Nuevo("Invite or add members", "Invitar o añadir miembros"), mas: "invite add user usuario varios several alta", soloDueno: true},
	{pagina: "miembros", ancla: "inv-t", titulo: idioma.Nuevo("Invite by link", "Invitar por enlace"), mas: "invitacion invitation invite revocar revoke", soloDueno: true},
	{pagina: "miembros", ancla: "", titulo: idioma.Nuevo("Requests to join", "Peticiones para entrar"), mas: "solicitudes aceptar accept approve", soloDueno: true},
	{pagina: "miembros", ancla: "", titulo: idioma.Nuevo("Bring back someone recently removed", "Devolver a alguien quitado hace poco"), mas: "restaurar restore undo deshacer", soloDueno: true},
	{pagina: "equipos", ancla: "", titulo: idioma.Nuevo("Let the identity provider fill a team", "Permitir que el proveedor de identidad llene un equipo"), mas: "sso scim grupos groups sync sincronizar", soloDueno: true},
	{pagina: "externos", ancla: "", titulo: idioma.Nuevo("Remove or convert outside collaborators", "Quitar o hacer miembros a los colaboradores externos"), mas: "externo invitado guest acceso access invitacion", soloDueno: true},
	{pagina: "accesos", ancla: "", titulo: idioma.Nuevo("Access report: who can do what", "Informe de accesos: quién puede qué"), mas: "permisos permissions csv json auditoria audit", soloDueno: true},
	{pagina: "accesos", ancla: "", titulo: idioma.Nuevo("Review unused access and set a reminder", "Revisar accesos sin usar y poner un recordatorio"), mas: "retirar revoke reminder review limpieza", soloDueno: true},
	{pagina: "visibilidad", ancla: "ov-t", titulo: idioma.Nuevo("Organization visibility: public or private", "Visibilidad de la organización: pública o privada"), mas: "hacer publica hacer privada ocultar hide public private", soloDueno: true},
	{pagina: "roles", ancla: "rp-nuevo-t", titulo: idioma.Nuevo("Create a custom role", "Crear un rol propio"), mas: "permisos permissions roles", soloDueno: true},
	{pagina: "cargos", ancla: "cg-dar-t", titulo: idioma.Nuevo("Give or remove a duty", "Dar o quitar un cargo"), mas: "seguridad facturacion security billing delegar delegate", soloDueno: true},

	{pagina: "reglas", ancla: "reglas-t", titulo: idioma.Nuevo("Maximum visibility of projects", "Visibilidad máxima de los proyectos"), mas: "prohibir publicos public private tope minimos", soloDueno: true},
	{pagina: "reglas", ancla: "reglas-t", titulo: idioma.Nuevo("Require another person to merge each change", "Exigir que otra persona una cada cambio"), mas: "revision review aprobacion approval merge land", soloDueno: true},
	{pagina: "reglas", ancla: "vistos_org", titulo: idioma.Nuevo("Approvals needed to merge a proposal", "Vistos buenos para unir una propuesta"), mas: "revision review conversaciones resueltas resolved caducar dismiss merge quien puede aprobar who can approve", soloDueno: true},
	{pagina: "reglas", ancla: "reglas-t", titulo: idioma.Nuevo("Forbid pushing to external repositories", "Prohibir el envío a repositorios externos"), mas: "espejo mirror git push github", soloDueno: true},
	{pagina: "reglas", ancla: "dias", titulo: idioma.Nuevo("Maximum token lifetime", "Caducidad máxima de tokens"), mas: "expira expiry dias days vida", soloDueno: true},
	{pagina: "reglas", ancla: "miembros-t", titulo: idioma.Nuevo("Only owners create projects or teams or give outside access", "Solo los dueños crean proyectos o equipos o dan acceso a gente de fuera"), mas: "privilegios miembros privileges externos invitar invite", soloDueno: true},
	{pagina: "reglas", ancla: "miembros-t", titulo: idioma.Nuevo("Base permission and role limit of members", "Permiso base y tope de rol de los miembros"), mas: "privilegios privileges default defecto internos publicos", soloDueno: true},
	{pagina: "reglas", ancla: "incumple-t", titulo: idioma.Nuevo("What doesn’t comply today", "Lo que hoy no cumple"), mas: "revocar revoke tokens incumplen", soloDueno: true},
	{pagina: "congelacion", ancla: "ocg-nueva-t", titulo: idioma.Nuevo("Freeze the whole organization", "Congelar toda la organización"), mas: "ventana window freeze bloquear cambios", soloDueno: true},
	{pagina: "congelacion", ancla: "ocg-t", titulo: idioma.Nuevo("Remove a freeze window", "Quitar una ventana de congelación"), mas: "descongelar unfreeze", soloDueno: true},

	{pagina: "identidad-ci", ancla: "ci-nueva-t", titulo: idioma.Nuevo("CI identity: create a policy (no stored secrets)", "Identidad de CI: crear una política (sin secretos guardados)"), mas: "oidc github actions gitlab token confianza trust", soloDueno: true},
	{pagina: "identidad-ci", ancla: "ci-pol-t", titulo: idioma.Nuevo("Turn off or delete a CI policy", "Apagar o borrar una política de CI"), mas: "identidad identity oidc", soloDueno: true},

	{pagina: "webhooks", ancla: "hk-nuevo-t", titulo: idioma.Nuevo("Create a webhook", "Crear un webhook"), mas: "telegram slack discord integracion integration aviso chat", soloDueno: true},
	{pagina: "webhooks", ancla: "hk-lista-t", titulo: idioma.Nuevo("Change, test or delete a webhook", "Cambiar, probar o borrar un webhook"), mas: "pausar pause secreto secret entregas deliveries reenviar", soloDueno: true},
	{pagina: "aplicaciones", ancla: "oapp-inst-t", titulo: idioma.Nuevo("Uninstall or approve applications", "Desinstalar o aprobar aplicaciones"), mas: "oauth apps politica policy aprobacion approval solicitudes", soloDueno: true},
	{pagina: "aplicaciones", ancla: "oapp-nueva-t", titulo: idioma.Nuevo("Create an application of the organization", "Crear una aplicación de la organización"), mas: "oauth developer client secreto secret app", soloDueno: true},
	{pagina: "referencias", ancla: "ref-t", titulo: idioma.Nuevo("Links to external references", "Referencias a otros sistemas"), mas: "prefijo prefix jira autolink enlaces", soloDueno: true},

	{pagina: "seguridad", ancla: "politica-t", titulo: idioma.Nuevo("Require two-step verification or a passkey", "Exigir verificación en dos pasos o passkey"), mas: "2fa mfa totp obligatorio", soloDueno: true},
	{pagina: "seguridad", ancla: "sso-t", titulo: idioma.Nuevo("Single sign-on (SSO)", "Inicio de sesión único (SSO)"), mas: "saml oidc okta azure dominios domains exigir grupos groups", soloDueno: true},
	{pagina: "seguridad", ancla: "scim-enlace-t", titulo: idioma.Nuevo("Provision accounts with SCIM", "Altas y bajas de cuentas con SCIM"), mas: "aprovisionamiento provisioning directorio directory sync token", soloDueno: true},
	{pagina: "seguridad", ancla: "dominio-t", titulo: idioma.Nuevo("Members only from your domains", "Miembros solo de tus dominios"), mas: "dominio domain correo email", soloDueno: true},
	{pagina: "seguridad", ancla: "sesion-t", titulo: idioma.Nuevo("Maximum session length", "Duración máxima de la sesión"), mas: "caducidad expiry timeout horas hours", soloDueno: true},
	{pagina: "seguridad", ancla: "correo-dominio-t", titulo: idioma.Nuevo("Email notifications only to your domains", "Avisos por correo solo a tus dominios"), mas: "dominio domain mail", soloDueno: true},
	{pagina: "seguridad", ancla: "", titulo: idioma.Nuevo("Tokens and sessions that reach the organization", "Tokens y sesiones que alcanzan la organización"), mas: "aprobar approve aprobacion revocar revoke permisos maximos agentes pat", soloDueno: true},
	{pagina: "seguridad", ancla: "cumplimiento-t", titulo: idioma.Nuevo("Who complies with what is required", "Quién cumple lo que se exige"), mas: "resumen seguridad security summary 2fa compliance", soloDueno: true},
	{pagina: "seguridad", ancla: "", titulo: idioma.Nuevo("Compare or copy another organization’s settings", "Comparar o copiar la configuración de otra organización"), mas: "clonar clone import importar", soloDueno: true},
	{pagina: "auditoria", ancla: "", titulo: idioma.Nuevo("Download the audit log and contributions", "Descargar la auditoría y las contribuciones"), mas: "csv jsonl export exportar registro log", soloDueno: true},
	{pagina: "auditoria", ancla: "", titulo: idioma.Nuevo("Audit log streaming", "Envío continuo de la auditoría"), mas: "siem s3 destino destination stream", soloDueno: true},
	{pagina: "redes", ancla: "redes-t", titulo: idioma.Nuevo("Allowed IP networks", "Redes IP permitidas"), mas: "allowlist lista blanca cidr firewall restringir", soloDueno: true},

	{pagina: "facturacion", ancla: "planes-t", titulo: idioma.Nuevo("Change or cancel the plan", "Cambiar o cancelar el plan"), mas: "contratar suscripcion subscription upgrade downgrade reanudar resume precios pricing", soloDueno: true},
	{pagina: "facturacion", ancla: "pago-t", titulo: idioma.Nuevo("Test payment method", "Método de pago de prueba"), mas: "tarjeta card cobro billing", soloDueno: true},
	{pagina: "facturacion", ancla: "fact-t", titulo: idioma.Nuevo("Invoices", "Facturas"), mas: "recibo receipt descargar download", soloDueno: true},
	{pagina: "patrocinio", ancla: "", titulo: idioma.Nuevo("Sponsorship page and tiers", "Página y niveles de patrocinio"), mas: "sponsor donaciones donations moneda currency", soloDueno: true},
	{pagina: "margen", ancla: "mg-t", titulo: idioma.Nuevo("Grace period before deleting", "Margen antes de borrar"), mas: "papelera recuperar restore delete eliminar", soloDueno: true},
	{pagina: "nombre", ancla: "nuevo-t", titulo: idioma.Nuevo("Change the organization’s name", "Cambiar el nombre de la organización"), mas: "renombrar rename direccion url slug handle", soloDueno: true},
	{pagina: "borrar", ancla: "bo-t", titulo: idioma.Nuevo("Delete the organization", "Borrar la organización"), mas: "eliminar delete baja cerrar", soloDueno: true},
}

// indiceOrgEquipos es lo de las páginas de cualquier miembro cuyo control solo ven el mantenedor y el dueño.
var indiceOrgEquipos = []ajEntrada{
	{pagina: "proyectos", ancla: "", titulo: idioma.Nuevo("Copy one project’s settings to others", "Copiar los ajustes de un proyecto a otros"), mas: "replicar clonar copy"},
	{pagina: "miembros", ancla: "miembros-lote", titulo: idioma.Nuevo("Add or remove several members from a team", "Poner o sacar de un equipo a varios miembros"), mas: "lote bulk marcados"},
	{pagina: "equipos", ancla: "eq-nuevo-t", titulo: idioma.Nuevo("Create a team", "Crear un equipo"), mas: "nuevo new grupo group"},
	{pagina: "equipos", ancla: "", titulo: idioma.Nuevo("Team members and maintainers", "Miembros y mantenedores de un equipo"), mas: "añadir quitar add remove peticiones requests"},
	{pagina: "equipos", ancla: "", titulo: idioma.Nuevo("Change a team’s access to projects", "Cambiar el acceso de un equipo a los proyectos"), mas: "permisos permissions rol role"},
	{pagina: "equipos", ancla: "", titulo: idioma.Nuevo("Review assignment within a team", "Reparto de revisiones de un equipo"), mas: "code review revisor reviewer turno"},
	{pagina: "equipos", ancla: "", titulo: idioma.Nuevo("Rename, move or delete a team", "Renombrar, mover o borrar un equipo"), mas: "descripcion description padre parent subequipo eliminar delete"},
	{pagina: "agentes", ancla: "ag-nuevo-t", titulo: idioma.Nuevo("Create an agent", "Crear un agente"), mas: "bot nuevo new"},
	{pagina: "agentes", ancla: "", titulo: idioma.Nuevo("Create several agents at once", "Crear varios agentes a la vez"), mas: "lote bulk tokens alta"},
	{pagina: "agentes", ancla: "ag-t", titulo: idioma.Nuevo("Pause all agents", "Pausar todos los agentes"), mas: "parar detener stop"},
	{pagina: "agentes", ancla: "ag-t", titulo: idioma.Nuevo("Agent limits, hours and queue rules", "Topes, horario y reglas de cola de los agentes"), mas: "configurar varios limits schedule modelo model troncos trunks"},
	{pagina: "agentes", ancla: "ag-t", titulo: idioma.Nuevo("Rotate or cut off agent tokens", "Renovar o cortar los tokens de los agentes"), mas: "rotar revocar revoke credenciales credentials clave key"},
}
