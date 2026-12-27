package rls

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"
)

// Scoped son las tablas con datos de una organización: llevan `org_id`, RLS activada y forzada, y una política. Cada tabla
// nueva con datos de una organización se añade aquí (en orden alfabético) y en su migración con jighub_rls_aplicar (docs/CUENTAS-Y-PERMISOS.md).
var Scoped = []string{
	"account_import_repos",
	"account_imports",
	"agent_errands",
	"agent_progress",
	"agent_question_settings",
	"agent_questions",
	"agent_token_usage",
	"analysis_alerted",
	"analysis_coverage",
	"analysis_dismissal",
	"analysis_dismissal_cause",
	"analysis_finding",
	"analysis_follow",
	"analysis_proposal_report",
	"analysis_report",
	"analysis_settings",
	"analysis_threshold",
	"api_token_org_cuts",
	"api_usage",
	"app_installations",
	"appeals",
	"audit_events",
	"audit_stream_queue",
	"audit_streams",
	"automation_rules",
	"automation_runs",
	"blame_cache",
	"change_authorship",
	"change_check_history",
	"change_checks",
	"change_marks",
	"change_seen",
	"code_file",
	"code_index_state",
	"code_search_counts",
	"code_search_state",
	"code_watches",
	"collection_items",
	"collections",
	"conv_comments",
	"conv_events",
	"conv_links",
	"conv_moderation",
	"conv_notices",
	"conv_reactions",
	"conv_refs",
	"conv_revisions",
	"conv_subscriptions",
	"conversation_pins",
	"conversation_summaries",
	"conversation_summary_requests",
	"conversation_visits",
	"deleted_backups",
	"deployment_events",
	"deployments",
	"deps_alert",
	"deps_file",
	"deps_package",
	"deps_state",
	"discussion_categories",
	"discussion_follows",
	"discussion_import_comments",
	"discussion_imports",
	"discussion_stale_settings",
	"discussion_poll_options",
	"discussion_poll_picks",
	"discussion_poll_votes",
	"discussion_transfers",
	"discussion_votes",
	"discussions",
	"environment_deployers",
	"environments",
	"events",
	"file_views",
	"first_contribution_holds",
	"freeze_passes",
	"freeze_windows",
	"held_contributions",
	"help_credits",
	"help_offers",
	"imported_authors",
	"incident_issues",
	"incident_notes",
	"incident_owners",
	"incident_queue_auto",
	"interaction_limits",
	"invoices",
	"issue_assignees",
	"issue_blocks",
	"issue_claims",
	"issue_cross_links",
	"issue_parent_history",
	"issue_exports",
	"issue_file_imports",
	"issue_filter_alerts",
	"issue_filters",
	"issue_images",
	"issue_import_comments",
	"issue_import_people",
	"issue_imports",
	"issue_land_links",
	"issue_parents",
	"issue_plan_pauses",
	"issue_queue",
	"issue_queue_askers",
	"issue_queue_attempts",
	"issue_queue_caps",
	"issue_queue_closed",
	"issue_queue_done",
	"issue_queue_drain",
	"issue_queue_hints",
	"issue_queue_settings",
	"project_halts",
	"project_help_wanted",
	"queue_breaker_stops",
	"queue_breakers",
	"saved_later",
	"stall_alert_settings",
	"stall_alerts",
	"stall_watch",
	"issue_scan_state",
	"issue_search",
	"issue_transfers",
	"issue_types",
	"issue_types_seeded",
	"issues",
	"jig_name_links",
	"label_applications",
	"label_merges",
	"labels",
	"labels_seeded",
	"land_check_skips",
	"land_clashes",
	"land_diary_cursor",
	"land_reviews",
	"leaked_secrets",
	"migration_notes",
	"migration_steps",
	"migrations",
	"milestones",
	"move_diff_cache",
	"move_diff_size",
	"notifications",
	"oauth_grant_org_approvals",
	"oauth_grant_org_cuts",
	"oauth_org_apps",
	"oauth_org_requests",
	"oauth_org_settings",
	"org_access_requests",
	"org_access_reviews",
	"org_autolinks",
	"org_agent_ceiling",
	"org_announcements",
	"org_blocks",
	"org_contacts",
	"org_custom_roles",
	"org_deletion_grace",
	"org_design_images",
	"org_designs",
	"org_discussions",
	"org_domains",
	"org_duties",
	"org_first_contribution_holds",
	"org_former_members",
	"org_images",
	"org_invitation_uses",
	"org_interaction_limits",
	"org_open_caps",
	"org_invitations",
	"org_links",
	"org_member_invites",
	"org_member_readmes",
	"org_members",
	"org_networks",
	"org_member_privileges",
	"org_new_project_settings",
	"org_properties",
	"org_quota_overrides",
	"org_rules",
	"org_subscriptions",
	"org_token_approval_policy",
	"org_token_approvals",
	"org_token_policy_since",
	"org_usage_days",
	"org_usage_months",
	"package_blobs",
	"package_files",
	"package_fixed_tags",
	"package_manifest_uses",
	"package_numbers",
	"package_pending_blobs",
	"package_tags",
	"package_versions",
	"packages",
	"path_current",
	"path_intents",
	"path_touch",
	"path_watches",
	"profile_pins",
	"project_access_requests",
	"project_announcements",
	"project_autolinks",
	"project_badge",
	"project_badge_key",
	"project_blocks",
	"project_card_data",
	"project_conduct",
	"project_covers",
	"project_deletions",
	"project_deploy_keys",
	"project_estimates",
	"project_exports",
	"project_facets",
	"project_figures",
	"project_gallery",
	"project_import_authors",
	"project_import_writes",
	"project_imports",
	"project_interaction",
	"project_lists",
	"project_mirror_runs",
	"project_mirrors",
	"project_now",
	"project_numbers",
	"project_own_labels",
	"project_property_values",
	"project_push_mirrors",
	"project_redirects",
	"project_reservations",
	"project_roles",
	"project_rules",
	"project_sites",
	"project_storage",
	"project_subscriptions",
	"project_templates",
	"project_transfer_requests",
	"project_upload_excluded",
	"project_usage_badge",
	"projects",
	"proposal_assignees",
	"proposal_auto_labels",
	"proposal_auto_merges",
	"proposal_backports",
	"proposal_changes",
	"proposal_checks",
	"proposal_file_views",
	"proposal_held_merges",
	"proposal_review_requests",
	"proposal_revisions",
	"proposal_settings",
	"proposal_trunks",
	"proposal_undos",
	"proposal_verdicts",
	"proposals",
	"pull_import_comments",
	"pull_imports",
	"purge_requests",
	"quarantine_stash",
	"recurring_issues",
	"release_assets",
	"release_attachments",
	"release_downloads",
	"release_fixes_pending",
	"request_file_versions",
	"request_files",
	"request_proofs",
	"request_undo_steps",
	"request_undos",
	"release_note_settings",
	"release_notices_pending",
	"release_watches",
	"releases",
	"replace_batch_items",
	"reports",
	"review_requests",
	"runner_projects",
	"runners",
	"sanctions",
	"scim_bajas",
	"scim_group_rest",
	"scim_resources",
	"scim_team_pending",
	"scim_tokens",
	"secret_scan_state",
	"secret_settings",
	"security_report_messages",
	"security_reports",
	"shared_replies",
	"source_commits",
	"sponsor_profiles",
	"sponsor_tiers",
	"sponsorships",
	"sso_connections",
	"sso_group_rules",
	"sso_saml_assertions",
	"sso_token_authorizations",
	"stars",
	"storage_holds",
	"swarm_notes",
	"symbol_def",
	"symbol_file",
	"task_accepts",
	"task_marks",
	"task_retention",
	"task_run_files",
	"task_run_log",
	"task_runs",
	"task_secret_runners",
	"task_secrets",
	"team_join_requests",
	"team_members",
	"teams",
	"test_case",
	"test_report",
	"token_budgets",
	"traffic_days",
	"traffic_items",
	"trash_entries",
	"trunk_counts",
	"trunk_index",
	"trunk_index_state",
	"trunk_notes",
	"trunk_owners",
	"trunk_settings",
	"trust_policies",
	"trust_policy_org_approvals",
	"trust_policy_org_cuts",
	"trust_token_uses",
	"upstream_pulls",
	"verify_runs",
	"webhook_deliveries",
	"webhooks",
	"wiki_aliases",
	"wiki_images",
	"wiki_pages",
	"wiki_revisions",
	"wiki_settings",
	"wiki_suggestions",
}

// Global son las tablas de la instalación, de una persona o de varias organizaciones a la vez: no tienen `org_id` y no
// llevan política. docs/diseno/RLS-INVENTARIO.md dice por qué cada una es global.
var Global = []string{
	"account_emails",
	"account_suspensions",
	"agent_backings",
	"agent_grants",
	"agent_hours",
	"agent_land_scope",
	"agent_limits",
	"agent_queue_rules",
	"agent_transfers",
	"agent_trunks",
	"agent_unindexed_lands",
	"api_idempotency_keys",
	"api_tokens",
	"app_listings",
	"app_screenshots",
	"app_withdrawals",
	"auth_ceremonies",
	"auth_throttle",
	"avatars",
	"client_versions",
	"closed_account_marks",
	"code_searches",
	"device_code_attempts",
	"device_codes",
	"dpop_proofs",
	"email_authorship_optouts",
	"email_codes",
	"email_confirmations",
	"event_marks",
	"follows",
	"former_security_addresses",
	"gallery_order",
	"gallery_topics",
	"identities",
	"instance_announcement",
	"instance_settings",
	"installation_keys",
	"jig_pending_closes",
	"jig_visibility_turns",
	"jigd_cortes",
	"jigd_emitidos",
	"known_devices",
	"login_alerts",
	"mail_days",
	"mail_retries",
	"mail_suppressed",
	"member_invites_sent",
	"moderation_actions",
	"muted_agents",
	"notice_sends",
	"notification_prefs",
	"oauth_apps",
	"oauth_codes",
	"oauth_grants",
	"oauth_tokens",
	"org_origins",
	"organizations",
	"osv_affected",
	"osv_sync",
	"plans",
	"profile_design_images",
	"profile_designs",
	"profile_links",
	"profile_status",
	"project_creations",
	"project_list_items",
	"project_text",
	"proposal_attempts",
	"purged_log",
	"push_devices",
	"recovery_codes",
	"renamed_names",
	"reputation",
	"reputation_marks",
	"saved_replies",
	"second_factor_challenges",
	"security_mails",
	"service_incident_updates",
	"service_incidents",
	"sessions",
	"signing_keys",
	"status_mail_queue",
	"status_subscribers",
	"status_subscription_requests",
	"storage_alerts",
	"storage_grants",
	"takedowns",
	"team_mention_sends",
	"terms_acceptances",
	"text_writes",
	"token_sightings",
	"topic_follows",
	"topic_info",
	"user_blocks",
	"waiting_snoozes",
	"user_handles",
	"user_issue_views",
	"user_totp",
	"users",
	"webauthn_credentials",
}

// infraPrefixes son tablas de las bibliotecas (goose, River): no son de jighub.
var infraPrefixes = []string{"goose_", "river_"}

// Querier es lo mínimo de un pool de pgx que necesitan las comprobaciones.
type Querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// VerifyRole comprueba que el rol de la aplicación obedece a la RLS: un superusuario o un rol con BYPASSRLS la salta entera,
// y en modo cloud eso es no tener aislamiento. El arranque en modo cloud falla si lo es.
func VerifyRole(ctx context.Context, db Querier) error {
	var user string
	var super, bypass bool
	if err := db.QueryRow(ctx, `SELECT current_user::text, rolsuper, rolbypassrls FROM pg_roles WHERE rolname = current_user`).Scan(&user, &super, &bypass); err != nil {
		return fmt.Errorf("rls: leyendo el rol de la base: %w", err) // idioma: no: arranque, para quien opera
	}
	if super || bypass {
		return fmt.Errorf("rls: el rol %q es superusuario o tiene BYPASSRLS: se salta el aislamiento por organización. En modo cloud pon en JIGHUB_DATABASE_URL un rol sin esos atributos", user) // idioma: no: arranque, para quien opera
	}
	return nil
}

// VerifyActive comprueba en la base que la política rige: una conexión entregada sin organización en el contexto no ve una fila
// ajena y una de mantenimiento sí. Falla si el pool se abrió sin el gancho de Install o si los ajustes de sesión no llegan.
func VerifyActive(ctx context.Context, db Querier) error {
	const q = `SELECT coalesce(jighub_rls_ok(gen_random_uuid()), false)`
	var seen bool
	if err := db.QueryRow(WithOrgs(ctx), q).Scan(&seen); err != nil {
		return fmt.Errorf("rls: comprobando la política: %w", err) // idioma: no: arranque, para quien opera
	}
	if seen {
		return fmt.Errorf("rls: una conexión sin organización ve filas ajenas: la seguridad por filas no está encendida en el pool") // idioma: no: arranque, para quien opera
	}
	if err := db.QueryRow(Maintenance(ctx, "comprobación de arranque"), q).Scan(&seen); err != nil { // idioma: no: arranque, para quien opera
		return fmt.Errorf("rls: comprobando la política: %w", err) // idioma: no: arranque, para quien opera
	}
	if !seen {
		return fmt.Errorf("rls: el contexto de mantenimiento no ve las filas: las renovaciones, la administración y las tareas de fondo no funcionarían") // idioma: no: arranque, para quien opera
	}
	return nil
}

// VerifySchema comprueba que todas las tablas del esquema actual están clasificadas y que las de organización tienen la RLS
// puesta. Devuelve todos los fallos juntos.
//
// Con adelantada (la base tiene migraciones que este binario no trae: es de una versión posterior, y esta sigue atendiendo o ha
// vuelto a arrancar, docs/ACTUALIZAR.md) se admiten las tablas que no conoce, salvo las que tienen org_id sin RLS forzada y
// política. Lo demás falla igual, también una tabla del inventario que ya no existe.
func VerifySchema(ctx context.Context, db Querier, adelantada bool) error {
	rows, err := db.Query(ctx, `
		SELECT c.relname::text, c.relrowsecurity, c.relforcerowsecurity,
		       EXISTS (SELECT 1 FROM pg_policy p WHERE p.polrelid = c.oid),
		       EXISTS (SELECT 1 FROM pg_attribute a WHERE a.attrelid = c.oid AND a.attname = 'org_id' AND NOT a.attisdropped AND a.attnum > 0)
		FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = current_schema() AND c.relkind IN ('r', 'p') AND NOT c.relispartition
		ORDER BY 1`)
	if err != nil {
		return fmt.Errorf("rls: leyendo el catálogo: %w", err) // idioma: no: arranque, para quien opera
	}
	defer rows.Close()
	scoped, global := set(Scoped), set(Global)
	var bad []string
	seen := map[string]bool{}
	for rows.Next() {
		var name string
		var enabled, forced, policy, hasOrg bool
		if err := rows.Scan(&name, &enabled, &forced, &policy, &hasOrg); err != nil {
			return err
		}
		seen[name] = true
		switch {
		case isInfra(name):
		case scoped[name]:
			if !hasOrg || !enabled || !forced || !policy {
				bad = append(bad, fmt.Sprintf("%s: es de organización pero le falta %s", name, missing(hasOrg, enabled, forced, policy))) // idioma: no: arranque, para quien opera
			}
		case global[name]:
			if enabled || hasOrg {
				bad = append(bad, name+": está en Global pero tiene org_id o RLS (¿debería estar en Scoped?)") // idioma: no: arranque, para quien opera
			}
		case adelantada:
			if hasOrg && (!enabled || !forced || !policy) {
				bad = append(bad, fmt.Sprintf("%s: tabla de una versión posterior con org_id a la que le falta %s", name, missing(hasOrg, enabled, forced, policy))) // idioma: no: arranque, para quien opera
			}
		default:
			bad = append(bad, name+": sin clasificar (añádela a rls.Scoped con jighub_rls_aplicar, o a rls.Global con su porqué en docs/diseno/RLS-INVENTARIO.md)") // idioma: no: arranque, para quien opera
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, t := range append(append([]string{}, Scoped...), Global...) {
		if !seen[t] {
			bad = append(bad, t+": está en el inventario pero no existe en la base") // idioma: no: arranque, para quien opera
		}
	}
	if len(bad) > 0 {
		sort.Strings(bad)
		return fmt.Errorf("rls: inventario de tablas con fallos:\n  %s", strings.Join(bad, "\n  ")) // idioma: no: arranque, para quien opera
	}
	return nil
}

func missing(hasOrg, enabled, forced, policy bool) string {
	var m []string
	if !hasOrg {
		m = append(m, "la columna org_id") // idioma: no: arranque, para quien opera
	}
	if !enabled {
		m = append(m, "ENABLE ROW LEVEL SECURITY")
	}
	if !forced {
		m = append(m, "FORCE ROW LEVEL SECURITY")
	}
	if !policy {
		m = append(m, "la política") // idioma: no: arranque, para quien opera
	}
	return strings.Join(m, ", ")
}

func isInfra(name string) bool {
	for _, p := range infraPrefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

func set(l []string) map[string]bool {
	m := make(map[string]bool, len(l))
	for _, t := range l {
		m[t] = true
	}
	return m
}
