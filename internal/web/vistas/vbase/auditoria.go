package vbase

import (
	"jighub/internal/audit"
)

var AuditLabels = map[string]string{
	"incident.claim": "Tomó un incidente", "incident.release": "Soltó un incidente", "incident.note": "Escribió una nota de incidente", "incident.note.delete": "Borró una nota de incidente",
	"incident.queue": "Mandó un incidente a la cola", "incident.queue_auto": "Cambió que los incidentes vayan solos a la cola",
	"auth.login.passkey": "Entró con passkey", "auth.login.github": "Entró con GitHub", "auth.login.google": "Entró con Google",
	"auth.login.recovery": "Entró con enlace de recuperación", "auth.login.failed": "Entrada fallida", "auth.logout": "Salió",
	"auth.login.new_device": "Entró desde un dispositivo nuevo", "auth.session.revoked": "Cerró una sesión", "auth.session.revoked_others": "Cerró las demás sesiones",
	"auth.access.closed":        "Cerró sesiones y accesos desde el servidor",
	"instance.import.forgotten": "Cerró lo que dejó una importación sin terminar",
	"project.restore.closed":    "Cerró un proyecto borrado que volvió con un respaldo",
	"project.restore.kept":      "Se salvó un proyecto borrado al restaurar un respaldo",
	"instance.restore.purged":   "Volvió a eliminar lo que un respaldo había traído de vuelta",
	"instance.notice.set":       "Puso un aviso en la instalación", "instance.notice.cleared": "Quitó el aviso de la instalación",
	"instance.alerts.changed": "Cambió los avisos de la instalación",
	"instance.limits.changed": "Cambió un límite de peticiones", "instance.usage.read": "Sacó el informe de uso de la instalación",
	"instance.signin_notice.updated": "Cambió el aviso de la pantalla de entrada",
	"instance.inactive.policy":       "Cambió la desactivación de cuentas inactivas", "instance.inactive.disabled": "Desactivó cuentas inactivas",
	"instance.maintenance.on": "Puso la instalación en solo lectura", "instance.maintenance.off": "Quitó el modo de solo lectura",
	"auth.signup": "Creó su cuenta", "auth.passkey.added": "Añadió una passkey", "auth.passkey.removed": "Quitó una passkey",
	"auth.identity.linked": "Vinculó una forma de entrada", "auth.identity.unlinked": "Desvinculó una forma de entrada",
	"token.created": "Creó un token", "token.revoked": "Revocó un token", "token.rotated": "Rotó un token",
	"token.exchanged": "Cambió un token por uno de jigd", "token.rejected": "Token rechazado", "signing_key.rotated": "Rotó la clave de firma",
	"org.created": "Creó la organización", "org.member.added": "Añadió un miembro", "org.member.role": "Cambió el rol de un miembro",
	"org.member.removed": "Quitó a un miembro", "account.access.cut": "Cortó lo guardado de una cuenta que salió", "org.invitation.created": "Creó una invitación", "org.invitation.used": "Se usó una invitación", "org.invitation.claimed": "Creó su cuenta con una invitación",
	"org.invitation.revoked": "Anuló una invitación", "org.invitation.rejected": "Rechazó una invitación", "team.created": "Creó un equipo", "team.deleted": "Borró un equipo",
	"team.member.added": "Añadió a un equipo", "team.member.removed": "Quitó de un equipo", "team.parent.set": "Cambió el equipo padre", "team.updated": "Cambió un equipo (nombre, descripción o reparto de revisiones)", "team.provider.allow": "Permitió que el proveedor de identidad llene un equipo",
	audit.TeamJoined: "Entró en un equipo", "team.join.requested": "Pidió entrar a un equipo", "team.join.cancelled": "Anuló su petición de entrar a un equipo", "team.join.rejected": "Rechazó una petición de entrar a un equipo",
	"team.maintainer.added": "Nombró un mantenedor de equipo", "team.maintainer.removed": "Quitó un mantenedor de equipo", "project.created": "Registró un proyecto",
	"project.role.set": "Dio acceso a un proyecto", "project.role.removed": "Quitó un acceso", audit.ProjectRoleExpiry: "Cambió la caducidad de un acceso", audit.ProjectRoleExpired: "Retiró un acceso que caducó", "project.visibility": "Cambió la visibilidad", audit.PublicReads: "Cambió la lectura sin cuenta",
	"project.jig.doubt": "El proyecto de jig se volvió a crear por fuera: quedó en duda", "project.jig.relinked": "Volvió a enlazar el proyecto de jig", "project.jig.unlinked": "Desligó el proyecto de jig: era otro",
	"project.updated": "Cambió el proyecto", audit.ProjectSections: "Encendió o apagó secciones del proyecto", "project.dependency.dismissed": "Descartó un aviso de dependencia", "project.dependency.reopened": "Reabrió un aviso de dependencia", "project.deleted": "Borró un proyecto", audit.ProjectTransferred: "Traspasó un proyecto", "proposal.merged": "Unió una propuesta", audit.ProposalLandedUnmarked: "Entró en el tronco una propuesta que no quedó marcada como unida", audit.ProposalAutoMergeOn: "Dejó pedido unir una propuesta cuando pase", audit.ProposalAutoMergeOff: "Se quitó la unión automática de una propuesta", audit.ProposalVerdict: "Revisó una propuesta", audit.ProposalVerdictWithdrawn: "Retiró su veredicto de una propuesta", audit.ReviewWithdrawn: "Retiró su visto bueno de un cambio", audit.ProposalVerdictDismissed: "Descartó un veredicto de una propuesta", audit.ProposalReviewSettings: "Cambió los ajustes de revisión de un proyecto", "code.revert": "Revirtió un cambio", audit.ProjectRenamed: "Cambió la dirección de un proyecto", audit.OrgRenamed: "Cambió el nombre de la organización", audit.AccountRenamed: "Cambió su nombre de usuario", "code.graft": "Llevó un cambio a una versión", "agent.created": "Creó un agente", "agent.updated": "Cambió el perfil de un agente",
	"agent.disabled": "Cambió el estado de un agente", "access.denied": "Acceso denegado",
	"project.visibility.sync": "Sincronizó la visibilidad con jig", "project.derive": "Derivó un proyecto", "project.pull_upstream": "Trajo lo nuevo del original", "project.presentation": "Cambió la presentación del proyecto", "project.cover.set": "Subió la imagen del proyecto", "project.cover.remove": "Quitó la imagen del proyecto", "project.discussion.category": "Cambió las categorías de discusiones", "project.discussion.import": "Trajo discusiones de un archivo", "project.discussion.inactivity": "Cambió el cierre de discusiones sin actividad",
	"approval.approve": "Aprobó un cambio", "approval.reject": "Rechazó un cambio", "approval.withdraw": "Retiró un cambio retenido", "tropiezo.resolve": "Marcó un tropiezo como resuelto", "moderation.resolve": "Resolvió un reporte", "moderation.block": "Bloqueó una cuenta",
	"moderation.appeal.resolve": "Resolvió una apelación", "moderation.org.block": "Bloqueó una cuenta en la organización", "moderation.org.unblock": "Quitó un bloqueo de la organización",
	"moderation.org.block.expired": "Venció un bloqueo temporal de la organización",
	"moderation.account.hide":      "Ocultó en bloque lo de una cuenta", "moderation.account.show": "Restauró en bloque lo de una cuenta",
	"moderation.org.held.setting": "Cambió la retención de primeras contribuciones en la organización",
	"moderation.org.limit.set":    "Limitó la interacción en la organización", "moderation.org.limit.lift": "Quitó el límite de interacción de la organización",
	"org.list.create": "Creó una lista de la organización", "org.list.update": "Cambió una lista de la organización", "org.list.delete": "Borró una lista de la organización",
	"audit.exported": "Exportó la auditoría", "user.disabled": "Desactivó una cuenta", "user.enabled": "Reactivó una cuenta",
	"instance.admin.granted": "Dio el rol de administración", "instance.admin.revoked": "Quitó el rol de administración",
	"storage.limit.set": "Cambió el tope de espacio de una persona", "storage.limit.cleared": "Devolvió una persona al tope de espacio de la instalación",
	"automation.created": "Creó una automatización", "automation.paused": "Pausó una automatización", "automation.enabled": "Encendió una automatización", "automation.updated": "Cambió una automatización",
	"automation.deleted": "Borró una automatización", "automation.disabled": "jighub apagó una automatización",
	"agent.limit.set": "Cambió el tope de agentes de una persona", "agent.limit.cleared": "Devolvió una persona al tope de agentes de la instalación",
}

// AuditOption es una opción de un desplegable.
type AuditOption struct{ Value, Label string }

func AuditLabel(action string) string {
	if l := AuditLabels[action]; l != "" {
		return l
	}
	return action
}
