package web_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// La fila de una cuenta borrada no se borra, así que ningún ON DELETE CASCADE hacia users salta. Cada columna que apunta a una
// cuenta tiene que estar aquí: en `bajaSeQuita` (tras el borrado no queda ninguna fila con la cuenta) o en `bajaSeQueda` con el
// motivo. Una tabla nueva hace fallar la prueba hasta que se trate en baja.sql o baja_resto.sql, y en la descarga de datos.

var bajaSeQuita = strings.Fields(`
account_emails.user_id analysis_follow.user_id agent_errands.account agent_errands.author agent_grants.user_id agent_hours.agent_id agent_limits.agent_id agent_progress.account agent_queue_rules.agent_id agent_token_usage.account_id
agent_transfers.agent_id agent_transfers.from_user agent_transfers.to_user
agent_trunks.agent_id api_tokens.user_id api_usage.user_id app_installations.user_id auth_ceremonies.user_id
avatars.user_id client_versions.user_id code_searches.user_id code_watches.user_id
conv_comments.pending_by
conv_notices.recipient_user_id conv_reactions.user_id conv_subscriptions.user_id device_codes.decided_by
discussion_follows.user_id discussion_poll_picks.user_id discussion_poll_votes.user_id discussion_votes.user_id email_authorship_optouts.user_id email_confirmations.user_id
change_seen.user_id environment_deployers.user_id file_views.user_id follows.followee_user_id follows.follower_id
former_security_addresses.user_id freeze_passes.user_id held_contributions.author_id help_credits.user_id help_offers.root_id help_offers.user_id identities.user_id incident_owners.user_id incident_queue_auto.user_id
issue_assignees.user_id issue_claims.user_id issue_filter_alerts.user_id issue_filters.owner_id issue_images.uploader_id
issue_import_people.user_id issue_queue.holder_user issue_queue_askers.assignee_id issue_queue_askers.user_id jig_name_links.user_id known_devices.user_id login_alerts.user_id
member_invites_sent.user_id moderation_actions.user_id muted_agents.user_id notice_sends.account
notice_sends.recipient org_access_requests.user_id notification_prefs.user_id notifications.user_id oauth_apps.owner_user_id oauth_codes.user_id
oauth_grants.user_id oauth_org_requests.user_id org_former_members.user_id org_members.user_id path_intents.user_id path_watches.user_id profile_design_images.user_id
profile_designs.user_id profile_links.user_id profile_pins.owner_user_id profile_status.user_id project_lists.user_id
project_access_requests.user_id project_roles.user_id project_subscriptions.user_id proposal_assignees.user_id proposal_auto_merges.requested_by proposal_backports.requested_by
proposal_file_views.user_id proposal_review_requests.user_id push_devices.user_id recovery_codes.user_id release_notices_pending.user_id release_watches.user_id
reputation.user_id reputation_marks.user_id saved_later.user_id saved_replies.user_id scim_resources.user_id scim_team_pending.user_id
second_factor_challenges.user_id sessions.user_id sponsor_profiles.user_id sponsorships.sponsor_id
stars.user_id storage_grants.user_id takedowns.author_id takedowns.user_id team_members.user_id team_mention_sends.account token_budgets.account_id topic_follows.user_id
trust_policies.agent_id user_blocks.blocker_id user_issue_views.user_id user_totp.user_id waiting_snoozes.user_id
webauthn_credentials.user_id
webhooks.daily_by`)

// Por qué se conserva cada una.
var bajaSeQueda = map[string]string{
	"lo que escribió o hizo, firmado por la cuenta ya sin datos": `
help_credits.recorded_by help_offers.replied_by
chapter_titles.written_by
change_authorship.author_id change_authorship.merger_id change_checks.reported_by_id change_marks.merger_id
conv_comments.author_id conv_events.charged_to conv_revisions.by_id deployment_events.actor_id
deployments.decided_by_id deployments.requested_by_id discussions.author_id incident_notes.author_id
instance_announcement.author_id issue_queue_attempts.written_by issue_queue_done.holder_user issues.author_id land_reviews.reviewer_id org_member_invites.invited_by
package_versions.published_by_id proposal_review_requests.requested_by proposal_verdicts.reviewer_id
proposals.author_id release_attachments.uploaded_by_id request_file_versions.by_id request_files.created_by request_files.owner_id
request_proofs.created_by request_proofs.owner_id
request_undos.created_by review_requests.requested_by_id
review_requests.requested_user_id security_report_messages.author_id security_reports.reporter_id
service_incident_updates.author_id service_incidents.opened_by swarm_notes.author
task_runs.actor_id wiki_images.uploaded_by wiki_pages.solo_author_id
wiki_revisions.author_id wiki_suggestions.author_id`,
	"moderación y bloqueos: siguen valiendo y pasan a otra cuenta con el mismo correo": `
account_suspensions.suspended_by account_suspensions.user_id analysis_dismissal.dismissed_by app_listings.reviewed_by
app_withdrawals.by_id appeals.resolved_by appeals.user_id conv_moderation.by_id conv_revisions.purged_by_id
deps_alert.dismissed_by discussions.hidden_by held_contributions.decided_by interaction_limits.created_by interaction_limits.lifted_by
land_reviews.body_purged_by_id land_reviews.resolution_purged_by_id leaked_secrets.state_by moderation_actions.by_id
moderation_actions.undone_by org_interaction_limits.created_by org_interaction_limits.lifted_by org_blocks.created_by org_blocks.user_id project_blocks.created_by project_blocks.user_id
project_sites.blocked_by proposal_verdicts.closed_by purge_requests.cancelled_by purge_requests.confirmed_by
purge_requests.requested_by reports.reporter_id reports.resolved_by reports.target_user_id sanctions.created_by
sanctions.lifted_by sanctions.user_id user_blocks.blocked_id`,
	"constancia que se conserva: sin IP, anulada, revocada, vencida o cancelada": `
account_imports.requested_by agent_questions.answered_by agent_questions.asker agent_questions.reviewed_by api_token_org_cuts.cut_by
queue_breaker_stops.agent_user queue_breaker_stops.responsible
api_tokens.created_by api_tokens.revoked_by automation_rules.assignee_user_id closed_account_marks.user_id
issue_exports.requested_by issue_file_imports.requested_by migrations.requested_by oauth_grant_org_cuts.cut_by
oauth_grants.approved_by oauth_grants.revoked_by org_invitation_uses.user_id org_access_requests.decided_by project_access_requests.decided_by org_invitations.claimed_by
org_invitations.created_by org_invitations.used_by org_member_invites.user_id org_origins.created_by
project_deletions.requested_by project_exports.requested_by project_imports.requested_by project_mirrors.created_by project_push_mirrors.created_by
project_reservations.requested_by project_transfer_requests.requested_by runners.owner_user_id runners.revoked_by
scim_tokens.created_by scim_tokens.revoked_by security_mails.user_id team_join_requests.decided_by team_join_requests.requested_by
terms_acceptances.user_id trust_policy_org_cuts.cut_by user_handles.user_id users.created_by users.responsible_user_id
webhooks.created_by wiki_suggestions.decided_by`,
	"quién creó, cambió o aprobó un ajuste: es del proyecto o de la organización": `
project_help_wanted.marked_by
oauth_grant_org_approvals.approved_by trust_policy_org_approvals.approved_by environments.locked_by_id freeze_passes.approved_by
agent_grants.set_by agent_hours.updated_by agent_limits.set_by agent_queue_rules.updated_by agent_trunks.updated_by analysis_proposal_report.uploaded_by analysis_report.uploaded_by test_report.uploaded_by
app_installations.installed_by audit_streams.created_by automation_rules.created_by
collections.created_by first_contribution_holds.enabled_by org_first_contribution_holds.enabled_by org_open_caps.updated_by freeze_windows.cancelled_by freeze_windows.created_by instance_settings.updated_by
issue_filters.created_by issue_import_people.proposed_by issue_queue.added_by issue_queue_done.added_by issue_queue_closed.added_by issue_queue_attempts.erased_by jig_name_links.created_by
oauth_apps.created_by oauth_org_apps.approved_by oauth_org_settings.updated_by org_agent_ceiling.updated_by org_autolinks.created_by
org_token_approval_policy.set_by org_token_approvals.approved_by sso_group_rules.created_by
org_discussions.updated_by org_domains.created_by org_duties.granted_by org_former_members.removed_by org_former_members.restore_by org_members.owner_offered_by org_custom_roles.created_by org_networks.updated_by
org_member_privileges.updated_by org_new_project_settings.updated_by org_quota_overrides.set_by org_rules.updated_by project_autolinks.created_by issue_queue_settings.paused_by
project_conduct.updated_by project_covers.uploaded_by project_halts.halted_by project_interaction.updated_by project_redirects.transferred_by
project_roles.created_by project_roles.expires_set_by project_rules.updated_by project_sites.enabled_by
project_templates.marked_by projects.archived_by projects.created_by recurring_issues.created_by
issue_plan_pauses.paused_by renamed_names.renamed_by reputation_marks.created_by runner_projects.added_by
sso_connections.created_by stall_alert_settings.updated_by queue_breakers.updated_by queue_breaker_stops.lifted_by storage_grants.set_by swarm_notes.obsolete_by swarm_notes.pinned_by
task_accepts.accepted_by task_retention.updated_by task_secret_runners.added_by
task_secrets.updated_by token_budgets.set_by topic_info.updated_by trust_policies.created_by`,
}

func TestBorrarLaCuentaClasificaCadaTabla(t *testing.T) {
	e := newEnv(t)
	known := map[string]int{}
	for _, c := range bajaSeQuita {
		known[c]++
	}
	for _, cols := range bajaSeQueda {
		for _, c := range strings.Fields(cols) {
			known[c]++
		}
	}
	for c, n := range known {
		if n > 1 {
			t.Errorf("%s está clasificada dos veces", c)
		}
	}
	rows, err := e.pl.Query(context.Background(), `SELECT r.relname || '.' || a.attname
		FROM pg_constraint c
		JOIN pg_class r ON r.oid = c.conrelid
		JOIN pg_attribute a ON a.attrelid = c.conrelid AND a.attnum = ANY(c.conkey)
		WHERE c.contype = 'f' AND c.confrelid = 'users'::regclass AND c.conparentid = 0`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	found := 0
	for rows.Next() {
		var col string
		if err := rows.Scan(&col); err != nil {
			t.Fatal(err)
		}
		found++
		if known[col] == 0 {
			t.Errorf("%s apunta a una cuenta y no está clasificada: trátala al borrar la cuenta y en «Descargar tus datos»", col)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if found == 0 {
		t.Fatal("la consulta del catálogo no encontró ninguna clave ajena")
	}
}

// Lo que la persona y su agente dejaron puesto o esperando: sale en la descarga y el borrado lo quita, lo anula o lo firma sin
// su nombre. Lo de otra persona no se toca.
func TestBorrarLaCuentaAnulaLoPendiente(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	svc := accounts.New(e.pl, authz.New(e.q.(*store.Queries)))
	user := func(handle string) store.User {
		u, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	pia, mara := user("pia"), user("mara")
	id := func(query string, args ...any) (v uuid.UUID) {
		t.Helper()
		if err := e.pl.QueryRow(ctx, query, args...).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	equipo := id(`SELECT id FROM organizations WHERE slug = 'equipo'`)
	jig := id(`SELECT id FROM projects WHERE slug = 'jig'`)
	bot := id(`INSERT INTO users (handle, display_name, kind, responsible_user_id) VALUES ('pia-bot', 'Bot', 'agent', $1) RETURNING id`, pia.ID)

	// «otra» es de mara; «hueco» es solo de pia y queda vacía.
	otra := id(`INSERT INTO organizations (slug, name) VALUES ('otra', 'Otra') RETURNING id`)
	hueco := id(`INSERT INTO organizations (slug, name) VALUES ('hueco', 'Hueco') RETURNING id`)
	e.sql(t, `INSERT INTO org_members (org_id, user_id, role) VALUES ($1, $2, 'owner'), ($3, $4, 'owner')`, otra, mara.ID, hueco, pia.ID)
	e.sql(t, `INSERT INTO audit_streams (org_id, slot, kind, format, name, url, secret_sealed) VALUES ($1, 1, 'https', 'jsonl', 'siem', 'https://pia.test/a', '\x01')`, hueco)

	// Reacción, voto y encuesta en lo de mara.
	comment := id(`INSERT INTO conv_comments (project_id, subject_kind, subject_key, author_kind, author_id, author_name, body)
		VALUES ($1, 'issue', '31', 'user', $2, 'mara', 'de mara') RETURNING id`, jig, mara.ID)
	e.sql(t, `INSERT INTO conv_reactions (comment_id, user_id, emoji) VALUES ($1, $2, '+1'), ($1, $3, '+1')`, comment, pia.ID, mara.ID)
	category := id(`INSERT INTO discussion_categories (project_id, slug, name) VALUES ($1, 'baja', 'Baja') RETURNING id`, jig)
	thread := id(`INSERT INTO discussions (project_id, number, category_id, title, author_id, author_name)
		VALUES ($1, 70, $2, 'hilo de mara', $3, 'mara') RETURNING id`, jig, category, mara.ID)
	option := id(`INSERT INTO discussion_poll_options (discussion_id, position, label) VALUES ($1, 1, 'una') RETURNING id`, thread)
	e.sql(t, `INSERT INTO discussion_votes (discussion_id, target_id, user_id) VALUES ($1, $1, $2)`, thread, pia.ID)
	e.sql(t, `INSERT INTO discussion_poll_votes (discussion_id, user_id, option_id) VALUES ($1, $2, $3)`, thread, pia.ID, option)
	e.sql(t, `INSERT INTO discussion_poll_picks (discussion_id, user_id, option_id) VALUES ($1, $2, $3)`, thread, pia.ID, option)

	// Un issue que su agente tiene en la cola, asignado a ella, y una pregunta sin contestar.
	issue := id(`INSERT INTO issues (project_id, number, title, author_kind, author_id, author_name)
		VALUES ($1, 31, 'de mara', 'user', $2, 'mara') RETURNING id`, jig, mara.ID)
	e.sql(t, `INSERT INTO issue_queue (issue_id, project_id, holder, holder_user, holder_owner, taken_at, expires_at)
		VALUES ($1, $2, 'pia-bot', $3, $4, now(), now() + interval '1 hour')`, issue, jig, bot, pia.ID)
	e.sql(t, `INSERT INTO issue_assignees (issue_id, name, kind, user_id, assigned_by) VALUES ($1, 'pia', 'person', $2, 'mara')`, issue, pia.ID)
	e.sql(t, `INSERT INTO agent_questions (project_id, agent, asker, owner, question, expires_at)
		VALUES ($1, 'pia-bot', $2, $3, 'sigo?', now() + interval '1 day')`, jig, bot, pia.ID)

	// Unión automática, traspaso pedido, invitación sin contestar, enlace usado y pase de congelación.
	proposal := id(`INSERT INTO proposals (project_id, number, title, base_tx, author_kind, author_id, author_name)
		VALUES ($1, 41, 'de mara', 1, 'user', $2, 'mara') RETURNING id`, jig, mara.ID)
	e.sql(t, `INSERT INTO proposal_auto_merges (proposal_id, project_id, rev, title_hash, requested_by) VALUES ($1, $2, 1, 'x', $3)`, proposal, jig, pia.ID)
	e.sql(t, `INSERT INTO project_transfer_requests (org_id, project_id, dest_org_id, requested_by, expires_at)
		VALUES ($1, $2, $3, $4, now() + interval '1 day')`, equipo, jig, otra, pia.ID)
	e.sql(t, `INSERT INTO org_member_invites (org_id, user_id, role, invited_by, expires_at) VALUES ($1, $2, 'reader', $3, now() + interval '1 day')`, otra, pia.ID, mara.ID)
	link := id(`INSERT INTO org_invitations (org_id, role, token_hash, created_by, expires_at)
		VALUES ($1, 'reader', '\x0a0b', $2, now() + interval '1 day') RETURNING id`, otra, mara.ID)
	e.sql(t, `INSERT INTO org_invitation_uses (invitation_id, user_id, org_id) VALUES ($1, $2, $3)`, link, pia.ID, otra)
	window := id(`INSERT INTO freeze_windows (project_id, starts_at, ends_at, reason) VALUES ($1, now(), now() + interval '1 day', 'corte') RETURNING id`, jig)
	e.sql(t, `INSERT INTO freeze_passes (project_id, window_id, user_id, reason, expires_at) VALUES ($1, $2, $3, 'urgente', now() + interval '1 day')`, jig, window, pia.ID)

	// Lo que dejó para después, y lo de mara.
	e.sql(t, `INSERT INTO waiting_snoozes (user_id, thing, until) VALUES ($1, 'issue:equipo/jig:31', now() + interval '1 day'),
		($2, 'issue:equipo/jig:99', now() + interval '1 day')`, pia.ID, mara.ID)

	// Cuentas de ritmo, tope de su agente y seguimientos.
	e.sql(t, `INSERT INTO member_invites_sent (user_id) VALUES ($1)`, pia.ID)
	e.sql(t, `INSERT INTO team_mention_sends (account, created_at) VALUES ($1, now())`, pia.ID)
	e.sql(t, `INSERT INTO notice_sends (account, recipient, stranger, mailed, created_at) VALUES ($1, $2, false, false, now())`, pia.ID, mara.ID)
	e.sql(t, `INSERT INTO agent_limits (agent_id, per_hour) VALUES ($1, 5)`, bot)
	e.sql(t, `INSERT INTO topic_follows (user_id, topic) VALUES ($1, 'compiladores')`, pia.ID)
	e.sql(t, `INSERT INTO release_notices_pending (project_id, user_id, subject, what, page) VALUES ($1, $2, 'v-baja', 'v', '/versiones/v-baja')`, jig, pia.ID)

	// Archivos que pidió preparar o subió.
	e.sql(t, `INSERT INTO project_exports (project_id, requested_by, state, expires_at) VALUES ($1, $2, 'ready', now() + interval '1 day')`, jig, pia.ID)
	e.sql(t, `INSERT INTO issue_exports (project_id, requested_by, state, expires_at) VALUES ($1, $2, 'ready', now() + interval '1 day')`, jig, pia.ID)
	e.sql(t, `INSERT INTO issue_file_imports (project_id, requested_by, expires_at) VALUES ($1, $2, now() + interval '1 day')`, jig, pia.ID)
	e.sql(t, `INSERT INTO account_imports (id, org_id, requested_by, provider, account, token_sealed)
		VALUES (gen_random_uuid(), $1, $2, 'github', 'pia-fuera', '\x01')`, equipo, pia.ID)

	// Su nombre copiado junto a su identificador.
	report := id(`INSERT INTO security_reports (project_id, reporter_id, reporter_name, title, body, advisory_credit)
		VALUES ($1, $2, 'pia', 'fallo', 'detalle', 'pia') RETURNING id`, jig, pia.ID)
	e.sql(t, `INSERT INTO security_report_messages (report_id, project_id, author_id, author_name, maintainer, body) VALUES ($1, $2, $3, 'pia', false, 'más')`, report, jig, pia.ID)
	release := id(`INSERT INTO releases (project_id, tag, tx, title, created_by) VALUES ($1, 'v-baja', 1, 'v', 'mara') RETURNING id`, jig)
	e.sql(t, `INSERT INTO release_attachments (release_id, name, size, sha256, storage_key, uploaded_by, uploaded_by_id) VALUES ($1, 'a', 1, 's', 'k', 'pia', $2)`, release, pia.ID)
	e.sql(t, `INSERT INTO trunk_owners (project_id, name, owner_kind, owner_id, owner_name) VALUES ($1, 'rama-pia', 'user', $2, 'pia')`, jig, pia.ID)
	body := id(`INSERT INTO conv_comments (project_id, subject_kind, subject_key, author_kind, author_id, author_name, body)
		VALUES ($1, 'wiki', '1', 'user', $2, 'pia', 'página') RETURNING id`, jig, pia.ID)
	page := id(`INSERT INTO wiki_pages (project_id, number, slug, title, comment_id, rev) VALUES ($1, 1, 'inicio', 'Inicio', $2, 1) RETURNING id`, jig, body)
	e.sql(t, `INSERT INTO wiki_revisions (page_id, project_id, rev, title, slug, author_id, author_kind, author_name)
		VALUES ($1, $2, 1, 'Inicio', 'inicio', $3, 'user', 'pia')`, page, jig, pia.ID)
	e.sql(t, `INSERT INTO wiki_images (project_id, name, mime, data, uploaded_by, uploaded_by_name) VALUES ($1, 'foto', 'image/png', '\x01', $2, 'pia')`, jig, pia.ID)

	// Un token recortado por una organización y una política de CI de su agente.
	token := id(`INSERT INTO api_tokens (user_id, name, prefix, token_hash, permissions, expires_at)
		VALUES ($1, 'recortado', 'jh_pat_yy', '\x0c0d', '{project.read}', now() + interval '1 day') RETURNING id`, pia.ID)
	e.sql(t, `INSERT INTO api_token_org_cuts (token_id, org_id, cut_by) VALUES ($1, $2, $3)`, token, equipo, mara.ID)
	policy := id(`INSERT INTO trust_policies (org_id, name, issuer, audience, conditions, agent_id, permissions, created_by)
		VALUES ($1, 'ci-pia', 'https://ci.test', 'jighub', '{"sub":"repo"}', $2, '{project.read}', $3) RETURNING id`, equipo, bot, pia.ID)
	e.sql(t, `INSERT INTO trust_policy_org_cuts (policy_id, org_id, cut_by) VALUES ($1, $2, $3)`, policy, equipo, mara.ID)

	// Gasto de tokens, presupuesto de su agente, notas de intentos de la cola y una tarea que espera aprobación.
	e.sql(t, `INSERT INTO agent_token_usage (project_id, account_id, key, day, model, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens)
		VALUES ($1, $2, 'k', current_date, 'modelo-de-pia', 1, 1, 0, 0), ($1, $3, 'k', current_date, 'modelo-ajeno', 1, 1, 0, 0)`, jig, bot, mara.ID)
	e.sql(t, `INSERT INTO token_budgets (project_id, account_id, period, tokens, since) VALUES ($1, $2, 'day', 100, now())`, jig, bot)
	e.sql(t, `INSERT INTO issue_queue_attempts (project_id, issue_id, agent, written_by, outcome, tried, why, ended_at)
		VALUES ($1, $2, 'pia-bot', $3, 'soltado', 'probé otra cosa', 'no salió', now()),
		       ($1, $2, 'mara-bot', $4, 'soltado', 'nota ajena', 'ajeno', now())`, jig, issue, bot, mara.ID)
	e.sql(t, `INSERT INTO issue_queue_done (project_id, issue_id, holder_user, holder) VALUES ($1, $2, $3, 'pia-bot'), ($1, $2, $4, 'mara-terminado')`,
		jig, issue, bot, mara.ID)
	e.sql(t, `INSERT INTO task_marks (project_id, task, kind, tx) VALUES ($1, 'publicar', 'pide:' || $2::uuid::text, 1)`, jig, pia.ID)
	e.sql(t, `INSERT INTO swarm_notes (project_id, body, agent, author, author_name, owner, expires_at)
		VALUES ($1, 'aviso de pia-bot', 'pia-bot', $2, 'pia-bot', $3, now() + interval '1 day'),
		       ($1, 'aviso de mara', '', $4, 'mara', $4, now() + interval '1 day')`, jig, bot, pia.ID, mara.ID)

	e.sql(t, `INSERT INTO agent_errands (project_id, account, agent, body, author, author_name, relation, expires_at)
		VALUES ($1, $2, 'pia-bot', 'usa la otra librería', $3, 'pia', 'responsable', now() + interval '1 day'),
		       ($1, $4, 'alfa', 'recado de mara', $4, 'mara', 'responsable', now() + interval '1 day')`, jig, bot, pia.ID, mara.ID)
	e.sql(t, `INSERT INTO agent_progress (project_id, account, agent, line, said_at, expires_at)
		VALUES ($1, $2, 'pia-bot', 'voy 3 de 5', now(), now() + interval '1 hour'),
		       ($1, $3, 'alfa', 'avance ajeno', now(), now() + interval '1 hour')`, jig, bot, mara.ID)

	// Un cargo en su organización y un borrado de proyecto que dejó programado.
	e.sql(t, `INSERT INTO org_duties (org_id, user_id, duty) VALUES ($1, $2, 'security')`, hueco, pia.ID)
	e.sql(t, `INSERT INTO project_deletions (project_id, requested_by, delete_at) VALUES ($1, $2, now() + interval '7 days')`, jig, pia.ID)

	// Lo que asignó a otra persona: la asignación se queda, sin su nombre.
	e.sql(t, `INSERT INTO issue_assignees (issue_id, name, kind, user_id, assigned_by) VALUES ($1, 'mara', 'person', $2, 'pia')`, issue, mara.ID)
	e.sql(t, `INSERT INTO proposal_assignees (project_id, number, name, kind, user_id, assigned_by) VALUES ($1, 41, 'mara', 'person', $2, 'pia')`, jig, mara.ID)

	// Lo de comunidad de una organización que se vacía: la fila de la organización se queda, así que no cae en cascada.
	for _, org := range []uuid.UUID{hueco, otra} {
		e.sql(t, `INSERT INTO shared_replies (org_id, title, body) VALUES ($1, 'gracias', 'texto')`, org)
		e.sql(t, `INSERT INTO org_contacts (org_id, location, contact_email) VALUES ($1, 'un lugar', 'hola@pia.test')`, org)
		e.sql(t, `INSERT INTO org_interaction_limits (org_id, kind, reason, created_by, expires_at)
			VALUES ($1, 'miembros', 'ruido', $2, now() + interval '1 day')`, org, mara.ID)
	}

	// La prueba de un pedido que escribió su agente y la de mara.
	e.sql(t, `INSERT INTO request_proofs (project_id, issue_number, rev, what, shots, created_by, owner_id, created_by_name, agent)
		VALUES ($1, 31, 1, 'prueba de pia-bot', '[{"caption":"pie de pia-bot"}]', $2, $3, 'pia-bot', true),
		       ($1, 31, 2, 'prueba ajena', '[]', $4, $4, 'mara', false)`, jig, bot, pia.ID, mara.ID)

	// La descarga, antes de borrar.
	c := accounts.Caller{Actor: authz.ActorOf(pia)}
	data, err := svc.Export(ctx, c, "http://localhost:8080")
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"paginas_de_wiki", "imagenes_de_wiki", "reacciones", "votos", "invitaciones_recibidas", "enlaces_de_invitacion_que_usaste",
		"asignaciones", "temas_que_sigues", "politicas_de_ci", "cuentas_que_trajiste", "tokens", "reportes_de_seguridad",
		"gasto_de_tokens", "intentos_de_la_cola", "notas_para_agentes", "recados_a_agentes", "en_que_van_tus_agentes", "tareas_que_pediste", "borrados_de_proyectos_que_programaste", "tareas_de_la_cola_terminadas", "pruebas_de_pedidos", "pospuesto_en_lo_que_espera_por_ti"} {
		raw, err := json.Marshal(data[key])
		if err != nil {
			t.Fatal(err)
		}
		if string(raw) == "[]" || string(raw) == "null" {
			t.Errorf("la descarga no trae «%s»", key)
		}
	}
	all, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	for _, other := range []string{"modelo-ajeno", "nota ajena", "aviso de mara", "mara-terminado", "recado de mara", "avance ajeno", "prueba ajena", "equipo/jig:99"} {
		if strings.Contains(string(all), other) {
			t.Errorf("la descarga trae %q, que es de otra persona", other)
		}
	}
	for _, want := range []string{`"cargos":["security"]`, `"anulado_en":["equipo"]`, `"anulada_en":["equipo"]`, "compiladores", "pia-fuera", "modelo-de-pia", "probé otra cosa", "prueba de pia-bot", "pie de pia-bot"} {
		if !strings.Contains(string(all), want) {
			t.Errorf("la descarga no trae %s", want)
		}
	}
	for _, secret := range []string{"token_sealed", "token_hash", "de mara"} {
		if strings.Contains(string(all), secret) {
			t.Errorf("la descarga trae %q, que no es suyo o es secreto", secret)
		}
	}

	if _, err := svc.CloseAccount(ctx, c, accounts.ClosingInput{Typed: "pia", InstanceOrg: equipo}); err != nil {
		t.Fatal(err)
	}

	for _, col := range bajaSeQuita {
		table, column, _ := strings.Cut(col, ".")
		if n := e.cuenta(t, `SELECT count(*) FROM `+table+` WHERE `+column+` IN (SELECT id FROM users WHERE deleted_at IS NOT NULL)`); n != 0 {
			t.Errorf("%s: quedan %d filas de la cuenta borrada", col, n)
		}
	}
	for _, check := range []struct {
		what, query string
		want        int
	}{
		{"lo que mara dejó para después se queda", `SELECT count(*) FROM waiting_snoozes`, 1},
		{"la reacción de mara se queda", `SELECT count(*) FROM conv_reactions`, 1},
		{"el turno en la cola se suelta", `SELECT count(*) FROM issue_queue WHERE holder = '' AND expires_at IS NULL AND release_reason = 'cuenta borrada'`, 1},
		{"la pregunta se retira", `SELECT count(*) FROM agent_questions WHERE state = 'withdrawn'`, 1},
		{"el traspaso pedido se cancela", `SELECT count(*) FROM project_transfer_requests WHERE outcome = 'cancelled'`, 1},
		{"la invitación se anula", `SELECT count(*) FROM org_member_invites WHERE outcome = 'revoked'`, 1},
		{"la organización vacía deja de enviar auditoría", `SELECT count(*) FROM audit_streams`, 0},
		{"las respuestas compartidas de la organización vacía se van y las de la otra se quedan", `SELECT count(*) FROM shared_replies`, 1},
		{"y su límite de participación igual", `SELECT count(*) FROM org_interaction_limits`, 1},
		{"y su contacto", `SELECT count(*) FROM org_contacts`, 1},
		{"exportaciones vencidas", `SELECT (SELECT count(*) FROM project_exports WHERE state = 'expired') + (SELECT count(*) FROM issue_exports WHERE state = 'expired')`, 2},
		{"el archivo subido vence", `SELECT count(*) FROM issue_file_imports WHERE state = 'expired'`, 1},
		{"la cuenta que traía se cancela sin token", `SELECT count(*) FROM account_imports WHERE state = 'canceled' AND token_sealed IS NULL`, 1},
		{"reporte y aviso sin su nombre", `SELECT count(*) FROM security_reports WHERE reporter_name LIKE 'cuenta-borrada-%' AND advisory_credit = reporter_name`, 1},
		{"mensajes del reporte", `SELECT count(*) FROM security_report_messages WHERE author_name LIKE 'cuenta-borrada-%'`, 1},
		{"adjunto de versión", `SELECT count(*) FROM release_attachments WHERE uploaded_by LIKE 'cuenta-borrada-%'`, 1},
		{"las asignaciones que hizo se quedan sin su nombre", `SELECT (SELECT count(*) FROM issue_assignees WHERE name = 'mara' AND assigned_by LIKE 'cuenta-borrada-%') + (SELECT count(*) FROM proposal_assignees WHERE name = 'mara' AND assigned_by LIKE 'cuenta-borrada-%')`, 2},
		{"dueño del tronco", `SELECT count(*) FROM trunk_owners WHERE owner_name LIKE 'cuenta-borrada-%'`, 1},
		{"historial de la wiki", `SELECT count(*) FROM wiki_revisions WHERE author_name LIKE 'cuenta-borrada-%'`, 1},
		{"queda el gasto de mara", `SELECT count(*) FROM agent_token_usage`, 1},
		{"la nota del intento se queda sin el nombre del agente", `SELECT count(*) FROM issue_queue_attempts WHERE agent LIKE 'cuenta-borrada-%' AND why = 'no salió'`, 1},
		{"el intento ajeno no se toca", `SELECT count(*) FROM issue_queue_attempts WHERE agent = 'mara-bot'`, 1},
		{"la tarea terminada se queda sin el nombre del agente", `SELECT count(*) FROM issue_queue_done WHERE holder LIKE 'cuenta-borrada-%'`, 1},
		{"la pregunta se queda sin el nombre del agente", `SELECT count(*) FROM agent_questions WHERE agent LIKE 'cuenta-borrada-%'`, 1},
		{"la nota para agentes se queda sin el nombre de la cuenta", `SELECT count(*) FROM swarm_notes WHERE body = 'aviso de pia-bot' AND agent LIKE 'cuenta-borrada-%' AND author_name = agent`, 1},
		{"la tarea pedida ya no avisa a nadie", `SELECT count(*) FROM task_marks WHERE kind LIKE 'pide:%'`, 0},
		{"la prueba de su agente se queda sin el nombre", `SELECT count(*) FROM request_proofs WHERE what = 'prueba de pia-bot' AND created_by_name LIKE 'cuenta-borrada-%'`, 1},
		{"la prueba de mara no se toca", `SELECT count(*) FROM request_proofs WHERE what = 'prueba ajena' AND created_by_name = 'mara'`, 1},
		{"lo de mara no se toca", `SELECT count(*) FROM conv_comments WHERE body = 'de mara' AND author_name = 'mara'`, 1},
	} {
		if n := e.cuenta(t, check.query); n != check.want {
			t.Errorf("%s: %d, se esperaba %d", check.what, n, check.want)
		}
	}
}
