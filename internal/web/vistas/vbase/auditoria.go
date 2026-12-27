package vbase

import (
	"context"

	"jighub/internal/audit"
	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// auditTexts son los nombres de las acciones de la auditoría. Otras zonas añaden las suyas con AuditText.
var auditTexts = map[string]idioma.Texto{
	"incident.claim":                  textos.OrgAAudIncidentClaim,
	"incident.release":                textos.OrgAAudIncidentRelease,
	"incident.note":                   textos.OrgAAudIncidentNote,
	"incident.note.delete":            textos.OrgAAudIncidentNoteDelete,
	"incident.queue":                  textos.OrgAAudIncidentQueue,
	"incident.queue_auto":             textos.OrgAAudIncidentQueueAuto,
	"auth.login.passkey":              textos.OrgAAudAuthLoginPasskey,
	"auth.login.github":               textos.OrgAAudAuthLoginGithub,
	"auth.login.google":               textos.OrgAAudAuthLoginGoogle,
	"auth.login.recovery":             textos.OrgAAudAuthLoginRecovery,
	"auth.login.failed":               textos.OrgAAudAuthLoginFailed,
	"auth.logout":                     textos.OrgAAudAuthLogout,
	"auth.login.new_device":           textos.OrgAAudAuthLoginNewDevice,
	"auth.session.revoked":            textos.OrgAAudAuthSessionRevoked,
	"auth.session.revoked_others":     textos.OrgAAudAuthSessionRevokedOthers,
	"auth.access.closed":              textos.OrgAAudAuthAccessClosed,
	"instance.import.forgotten":       textos.OrgAAudInstanceImportForgotten,
	"project.restore.closed":          textos.OrgAAudProjectRestoreClosed,
	"project.restore.kept":            textos.OrgAAudProjectRestoreKept,
	"instance.restore.purged":         textos.OrgAAudInstanceRestorePurged,
	"instance.notice.set":             textos.OrgAAudInstanceNoticeSet,
	"instance.notice.cleared":         textos.OrgAAudInstanceNoticeCleared,
	"instance.alerts.changed":         textos.OrgAAudInstanceAlertsChanged,
	"instance.limits.changed":         textos.OrgAAudInstanceLimitsChanged,
	"instance.usage.read":             textos.OrgAAudInstanceUsageRead,
	"instance.signin_notice.updated":  textos.OrgAAudInstanceSigninNoticeUpdated,
	"instance.inactive.policy":        textos.OrgAAudInstanceInactivePolicy,
	"instance.inactive.disabled":      textos.OrgAAudInstanceInactiveDisabled,
	"instance.maintenance.on":         textos.OrgAAudInstanceMaintenanceOn,
	"instance.maintenance.off":        textos.OrgAAudInstanceMaintenanceOff,
	"auth.signup":                     textos.OrgAAudAuthSignup,
	"auth.passkey.added":              textos.OrgAAudAuthPasskeyAdded,
	"auth.passkey.removed":            textos.OrgAAudAuthPasskeyRemoved,
	"auth.identity.linked":            textos.OrgAAudAuthIdentityLinked,
	"auth.identity.unlinked":          textos.OrgAAudAuthIdentityUnlinked,
	"token.created":                   textos.OrgAAudTokenCreated,
	"token.revoked":                   textos.OrgAAudTokenRevoked,
	"token.rotated":                   textos.OrgAAudTokenRotated,
	"token.exchanged":                 textos.OrgAAudTokenExchanged,
	"token.rejected":                  textos.OrgAAudTokenRejected,
	"signing_key.rotated":             textos.OrgAAudSigningKeyRotated,
	"org.created":                     textos.OrgAAudOrgCreated,
	"org.member.added":                textos.OrgAAudOrgMemberAdded,
	"org.member.role":                 textos.OrgAAudOrgMemberRole,
	"org.member.removed":              textos.OrgAAudOrgMemberRemoved,
	"account.access.cut":              textos.OrgAAudAccountAccessCut,
	"org.invitation.created":          textos.OrgAAudOrgInvitationCreated,
	"org.invitation.used":             textos.OrgAAudOrgInvitationUsed,
	"org.invitation.claimed":          textos.OrgAAudOrgInvitationClaimed,
	"org.invitation.revoked":          textos.OrgAAudOrgInvitationRevoked,
	"org.invitation.rejected":         textos.OrgAAudOrgInvitationRejected,
	"team.created":                    textos.OrgAAudTeamCreated,
	"team.deleted":                    textos.OrgAAudTeamDeleted,
	"team.member.added":               textos.OrgAAudTeamMemberAdded,
	"team.member.removed":             textos.OrgAAudTeamMemberRemoved,
	"team.parent.set":                 textos.OrgAAudTeamParentSet,
	"team.updated":                    textos.OrgAAudTeamUpdated,
	"team.provider.allow":             textos.OrgAAudTeamProviderAllow,
	audit.TeamJoined:                  textos.OrgAAudTeamJoined,
	"team.join.requested":             textos.OrgAAudTeamJoinRequested,
	"team.join.cancelled":             textos.OrgAAudTeamJoinCancelled,
	"team.join.rejected":              textos.OrgAAudTeamJoinRejected,
	"team.maintainer.added":           textos.OrgAAudTeamMaintainerAdded,
	"team.maintainer.removed":         textos.OrgAAudTeamMaintainerRemoved,
	"project.created":                 textos.OrgAAudProjectCreated,
	"project.role.set":                textos.OrgAAudProjectRoleSet,
	"project.role.removed":            textos.OrgAAudProjectRoleRemoved,
	audit.ProjectRoleExpiry:           textos.OrgAAudProjectRoleExpiry,
	audit.ProjectRoleExpired:          textos.OrgAAudProjectRoleExpired,
	"project.visibility":              textos.OrgAAudProjectVisibility,
	audit.PublicReads:                 textos.OrgAAudPublicReads,
	"project.jig.doubt":               textos.OrgAAudProjectJigDoubt,
	"project.jig.relinked":            textos.OrgAAudProjectJigRelinked,
	"project.jig.unlinked":            textos.OrgAAudProjectJigUnlinked,
	"project.updated":                 textos.OrgAAudProjectUpdated,
	audit.ProjectSections:             textos.OrgAAudProjectSections,
	"project.dependency.dismissed":    textos.OrgAAudProjectDependencyDismissed,
	"project.dependency.reopened":     textos.OrgAAudProjectDependencyReopened,
	"project.deleted":                 textos.OrgAAudProjectDeleted,
	audit.ProjectTransferred:          textos.OrgAAudProjectTransferred,
	"proposal.merged":                 textos.OrgAAudProposalMerged,
	audit.ProposalLandedUnmarked:      textos.OrgAAudProposalLandedUnmarked,
	audit.ProposalAutoMergeOn:         textos.OrgAAudProposalAutoMergeOn,
	audit.ProposalAutoMergeOff:        textos.OrgAAudProposalAutoMergeOff,
	audit.ProposalVerdict:             textos.OrgAAudProposalVerdict,
	audit.ProposalVerdictWithdrawn:    textos.OrgAAudProposalVerdictWithdrawn,
	audit.ReviewWithdrawn:             textos.OrgAAudReviewWithdrawn,
	audit.ProposalVerdictDismissed:    textos.OrgAAudProposalVerdictDismissed,
	audit.ProposalReviewSettings:      textos.OrgAAudProposalReviewSettings,
	"code.revert":                     textos.OrgAAudCodeRevert,
	audit.ProjectRenamed:              textos.OrgAAudProjectRenamed,
	audit.OrgRenamed:                  textos.OrgAAudOrgRenamed,
	audit.AccountRenamed:              textos.OrgAAudAccountRenamed,
	"code.graft":                      textos.OrgAAudCodeGraft,
	"agent.created":                   textos.OrgAAudAgentCreated,
	"agent.updated":                   textos.OrgAAudAgentUpdated,
	"agent.disabled":                  textos.OrgAAudAgentDisabled,
	"access.denied":                   textos.OrgAAudAccessDenied,
	"project.visibility.sync":         textos.OrgAAudProjectVisibilitySync,
	"project.derive":                  textos.OrgAAudProjectDerive,
	"project.pull_upstream":           textos.OrgAAudProjectPullUpstream,
	"project.presentation":            textos.OrgAAudProjectPresentation,
	"project.cover.set":               textos.OrgAAudProjectCoverSet,
	"project.cover.remove":            textos.OrgAAudProjectCoverRemove,
	"project.discussion.category":     textos.OrgAAudProjectDiscussionCategory,
	"project.discussion.import":       textos.OrgAAudProjectDiscussionImport,
	"project.proposal.import":         textos.OrgAAudProjectProposalImport,
	"project.change.comments.import":  textos.OrgAAudProjectChangeCommentsImport,
	"project.issues.import.assignees": textos.OrgAAudProjectIssuesImportAssignees,
	"project.discussion.inactivity":   textos.OrgAAudProjectDiscussionInactivity,
	"approval.approve":                textos.OrgAAudApprovalApprove,
	"approval.reject":                 textos.OrgAAudApprovalReject,
	"approval.withdraw":               textos.OrgAAudApprovalWithdraw,
	"tropiezo.resolve":                textos.OrgAAudTropiezoResolve,
	"moderation.resolve":              textos.OrgAAudModerationResolve,
	"moderation.block":                textos.OrgAAudModerationBlock,
	"moderation.appeal.resolve":       textos.OrgAAudModerationAppealResolve,
	"moderation.org.block":            textos.OrgAAudModerationOrgBlock,
	"moderation.org.unblock":          textos.OrgAAudModerationOrgUnblock,
	"moderation.org.block.expired":    textos.OrgAAudModerationOrgBlockExpired,
	"moderation.account.hide":         textos.OrgAAudModerationAccountHide,
	"moderation.account.show":         textos.OrgAAudModerationAccountShow,
	"moderation.org.held.setting":     textos.OrgAAudModerationOrgHeldSetting,
	"moderation.org.limit.set":        textos.OrgAAudModerationOrgLimitSet,
	"moderation.org.limit.lift":       textos.OrgAAudModerationOrgLimitLift,
	"org.list.create":                 textos.OrgAAudOrgListCreate,
	"org.list.update":                 textos.OrgAAudOrgListUpdate,
	"org.list.delete":                 textos.OrgAAudOrgListDelete,
	"audit.exported":                  textos.OrgAAudAuditExported,
	"user.disabled":                   textos.OrgAAudUserDisabled,
	"user.enabled":                    textos.OrgAAudUserEnabled,
	"instance.admin.granted":          textos.OrgAAudInstanceAdminGranted,
	"instance.admin.revoked":          textos.OrgAAudInstanceAdminRevoked,
	"storage.limit.set":               textos.OrgAAudStorageLimitSet,
	"storage.limit.cleared":           textos.OrgAAudStorageLimitCleared,
	"automation.created":              textos.OrgAAudAutomationCreated,
	"automation.paused":               textos.OrgAAudAutomationPaused,
	"automation.enabled":              textos.OrgAAudAutomationEnabled,
	"automation.updated":              textos.OrgAAudAutomationUpdated,
	"automation.deleted":              textos.OrgAAudAutomationDeleted,
	"automation.disabled":             textos.OrgAAudAutomationDisabled,
	"agent.limit.set":                 textos.OrgAAudAgentLimitSet,
	"agent.limit.cleared":             textos.OrgAAudAgentLimitCleared,
}

// AuditLabels son los mismos nombres en español, por acción.
var AuditLabels = func() map[string]string {
	m := make(map[string]string, len(auditTexts))
	for k, t := range auditTexts {
		m[k] = t.En(idioma.ES)
	}
	return m
}()

// AuditText anota el nombre de una acción en los dos idiomas.
func AuditText(action string, t idioma.Texto) {
	auditTexts[action] = t
	AuditLabels[action] = t.En(idioma.ES)
}

// AuditLabelIn es AuditLabel en el idioma de ctx.
func AuditLabelIn(ctx context.Context, action string) string {
	if t, ok := auditTexts[action]; ok && AuditLabels[action] == t.En(idioma.ES) {
		return t.T(ctx)
	}
	return AuditLabel(action)
}

// AuditOption es una opción de un desplegable.
type AuditOption struct{ Value, Label string }

func AuditLabel(action string) string {
	if l := AuditLabels[action]; l != "" {
		return l
	}
	return action
}
