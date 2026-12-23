package rls

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"
)

// Scoped son las tablas con datos de una organización: llevan `org_id`, RLS activada y forzada, y una política. Cada tabla
// nueva con datos de una organización se añade aquí y en su migración con jighub_rls_aplicar (docs/CUENTAS-Y-PERMISOS.md).
var Scoped = []string{
	"agent_questions", "api_usage",
	"analysis_alerted", "analysis_coverage", "analysis_dismissal", "analysis_finding", "analysis_report", "analysis_settings",
	"account_import_repos", "account_imports", "api_token_org_cuts", "app_installations", "appeals", "audit_events", "audit_stream_queue", "audit_streams", "automation_rules", "automation_runs", "blame_cache", "change_authorship", "change_marks", "board_fields", "board_items", "board_iterations", "board_numbers",
	"board_options", "board_rules", "board_user_views", "board_values", "board_view_defaults", "board_views", "boards", "change_check_history", "change_checks",
	"code_file", "code_index_state", "collection_items", "collections", "deleted_backups", "deps_alert", "deps_file", "deps_package", "deps_state", "conv_comments", "conv_events", "conv_links",
	"conv_moderation", "conv_notices", "conv_reactions", "conv_refs", "conv_revisions", "conv_subscriptions",
	"discussion_categories", "discussion_poll_options", "discussion_poll_votes", "discussion_votes", "discussions", "events",
	"file_views", "imported_authors", "incident_notes", "incident_owners", "interaction_limits", "invoices", "issue_assignees", "issue_blocks", "issue_queue",
	"issue_exports", "project_exports", "issue_file_imports", "issue_filter_alerts", "issue_images", "issue_filters",
	"discussion_import_comments", "discussion_imports", "issue_import_comments", "issue_import_people", "issue_imports", "issue_land_links", "issue_parents", "issue_scan_state", "issue_transfers", "issue_types", "issue_types_seeded", "issues", "jig_name_links",
	"label_applications", "label_merges", "leaked_secrets", "secret_scan_state", "secret_settings", "labels", "labels_seeded", "land_check_skips", "land_clashes", "land_reviews", "migration_notes", "migration_steps",
	"migrations", "milestones", "notifications", "org_autolinks", "org_blocks", "org_design_images", "org_designs", "org_discussions", "org_domains", "org_token_policy_since", "org_invitations", "org_member_invites", "org_members", "org_networks", "org_quota_overrides", "org_rules",
	"oauth_org_apps", "org_new_project_settings", "org_properties", "project_property_values", "project_autolinks", "project_own_labels", "oauth_org_requests", "oauth_org_settings", "org_subscriptions", "package_files", "package_numbers", "package_tags", "package_versions", "packages", "path_current", "path_touch", "path_watches", "profile_pins", "project_blocks", "project_conduct", "project_covers", "project_deploy_keys", "project_facets", "project_figures", "project_gallery", "project_import_authors", "project_import_writes",
	"project_imports", "project_interaction", "project_lists", "project_mirror_runs", "project_mirrors", "project_numbers", "project_push_mirrors", "project_redirects", "project_reservations", "project_roles", "project_rules", "project_sites", "project_templates",
	"project_storage", "storage_holds", "project_subscriptions", "project_transfer_requests", "projects", "proposal_auto_merges", "proposal_changes", "proposal_checks", "proposal_review_requests", "proposal_revisions",
	"proposal_settings", "proposal_trunks", "proposals", "pull_import_comments", "pull_imports", "purge_requests", "recurring_issues", "release_assets", "release_note_settings",
	"release_attachments", "release_downloads", "release_watches", "releases", "reports", "review_requests", "runner_projects", "runners", "sanctions", "security_report_messages", "security_reports", "scim_bajas", "scim_resources", "scim_team_pending",
	"snippet_comments", "snippet_versions", "snippets",
	"scim_tokens", "source_commits", "sponsor_profiles", "sponsor_tiers", "sponsorships", "sso_connections", "sso_saml_assertions", "sso_token_authorizations", "stars", "symbol_def",
	"symbol_file", "task_accepts", "task_marks", "task_run_files", "task_run_log", "task_runs", "task_secret_runners", "task_secrets", "team_join_requests", "team_members", "teams", "traffic_days", "traffic_items", "trunk_counts", "trunk_index", "trunk_index_state", "trunk_notes", "trunk_owners", "trunk_settings",
	"freeze_passes", "freeze_windows", "trust_policies", "trust_token_uses", "upstream_pulls", "verify_runs", "webhook_deliveries", "webhooks",
	"deployment_events", "deployments", "environment_deployers", "environments",
	"wiki_aliases", "wiki_images", "wiki_pages", "wiki_revisions", "wiki_settings",
}

// Global son las tablas de la instalación, de una persona o de varias organizaciones a la vez: no tienen `org_id` y no
// llevan política. docs/diseno/RLS-INVENTARIO.md dice por qué cada una es global.
var Global = []string{
	"event_marks", "jig_pending_closes", "jig_visibility_turns", "storage_alerts", "storage_grants", "agent_backings", "agent_grants", "agent_limits", "agent_hours", "agent_trunks", "project_creations", "proposal_attempts", "project_text", "purged_log", "text_writes", "account_emails", "account_suspensions", "terms_acceptances", "api_tokens", "auth_ceremonies", "auth_throttle", "device_code_attempts", "device_codes", "dpop_proofs", "email_authorship_optouts", "email_codes", "email_confirmations", "follows", "topic_follows", "former_security_addresses", "identities", "instance_settings", "known_devices", "login_alerts", "mail_days", "moderation_actions", "muted_agents", "notice_sends",
	"app_listings", "app_screenshots", "app_withdrawals", "avatars", "oauth_apps", "oauth_codes", "org_origins", "osv_affected", "osv_sync", "oauth_grants", "oauth_tokens", "notification_prefs", "organizations", "plans", "profile_design_images", "profile_designs", "profile_links", "profile_status", "project_list_items",
	"member_invites_sent", "team_mention_sends", "recovery_codes", "reputation", "reputation_marks", "saved_replies", "second_factor_challenges", "security_mails", "sessions", "signing_keys",
	"mail_retries", "mail_suppressed",
	"push_devices",
	"renamed_names", "topic_info", "user_blocks", "user_handles", "user_totp", "users", "webauthn_credentials",
	"service_incidents", "service_incident_updates",
	"instance_announcement",
	"status_subscribers", "status_subscription_requests", "status_mail_queue",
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
		return fmt.Errorf("rls: leyendo el rol de la base: %w", err)
	}
	if super || bypass {
		return fmt.Errorf("rls: el rol %q es superusuario o tiene BYPASSRLS: se salta el aislamiento por organización. En modo cloud usa un rol sin esos atributos (docs/DESPLIEGUE.md)", user)
	}
	return nil
}

// VerifyActive comprueba en la base que la política rige: una conexión entregada sin organización en el contexto no ve una fila
// ajena y una de mantenimiento sí. Falla si el pool se abrió sin el gancho de Install o si los ajustes de sesión no llegan.
func VerifyActive(ctx context.Context, db Querier) error {
	const q = `SELECT coalesce(jighub_rls_ok(gen_random_uuid()), false)`
	var seen bool
	if err := db.QueryRow(WithOrgs(ctx), q).Scan(&seen); err != nil {
		return fmt.Errorf("rls: comprobando la política: %w", err)
	}
	if seen {
		return fmt.Errorf("rls: una conexión sin organización ve filas ajenas: la seguridad por filas no está encendida en el pool")
	}
	if err := db.QueryRow(Maintenance(ctx, "comprobación de arranque"), q).Scan(&seen); err != nil {
		return fmt.Errorf("rls: comprobando la política: %w", err)
	}
	if !seen {
		return fmt.Errorf("rls: el contexto de mantenimiento no ve las filas: las renovaciones, la administración y las tareas de fondo no funcionarían")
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
		return fmt.Errorf("rls: leyendo el catálogo: %w", err)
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
				bad = append(bad, fmt.Sprintf("%s: es de organización pero le falta %s", name, missing(hasOrg, enabled, forced, policy)))
			}
		case global[name]:
			if enabled || hasOrg {
				bad = append(bad, name+": está en Global pero tiene org_id o RLS (¿debería estar en Scoped?)")
			}
		case adelantada:
			if hasOrg && (!enabled || !forced || !policy) {
				bad = append(bad, fmt.Sprintf("%s: tabla de una versión posterior con org_id a la que le falta %s", name, missing(hasOrg, enabled, forced, policy)))
			}
		default:
			bad = append(bad, name+": sin clasificar (añádela a rls.Scoped con jighub_rls_aplicar, o a rls.Global con su porqué en docs/diseno/RLS-INVENTARIO.md)")
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, t := range append(append([]string{}, Scoped...), Global...) {
		if !seen[t] {
			bad = append(bad, t+": está en el inventario pero no existe en la base")
		}
	}
	if len(bad) > 0 {
		sort.Strings(bad)
		return fmt.Errorf("rls: inventario de tablas con fallos:\n  %s", strings.Join(bad, "\n  "))
	}
	return nil
}

func missing(hasOrg, enabled, forced, policy bool) string {
	var m []string
	if !hasOrg {
		m = append(m, "la columna org_id")
	}
	if !enabled {
		m = append(m, "ENABLE ROW LEVEL SECURITY")
	}
	if !forced {
		m = append(m, "FORCE ROW LEVEL SECURITY")
	}
	if !policy {
		m = append(m, "la política")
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
