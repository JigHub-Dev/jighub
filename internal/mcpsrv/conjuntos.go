package mcpsrv

import (
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Las herramientas pasan de 200 y sus descripciones le cuestan a un agente decenas de miles de tokens por sesión:
// /mcp?toolsets=codigo,issues anuncia solo esos conjuntos y /mcp?readonly=1 solo las de lectura. Ahorra contexto, no
// protege nada: lo que un agente puede hacer lo dice su token.
//
// Aquí está el reparto entero. Una herramienta nueva va en un conjunto (lo exige TestTodaHerramientaTieneConjunto) y,
// si borra, sustituye, deshace o manda algo fuera, también en destructiveTools. Si solo escribe con PUT o DELETE, en
// idempotentTools; si llama a algo de fuera de jighub, en openWorldTools.

// basicToolset va en toda conexión: quién soy y mi trabajo, dónde estoy, preguntar y recoger la respuesta, si puedo entrar cambios,
// esperar a que algo pase y la ayuda.
const basicToolset = "basico"

type toolset struct {
	name  string
	tools []string
}

var toolsets = []toolset{
	{basicToolset, []string{"my_work", "my_status", "my_access", "get_project", "ask_question", "get_answer", "withdraw_question", "can_land", "wait_for",
		"read_many", "search_help", "read_help", "whats_new", "read_link", "web_link", "what_can_i_do", "project_card", "list_agent_notes", "save_agent_note",
		"read_errands", "ack_errand"}},
	{"codigo", []string{
		"read_file", "find_files", "list_files", "write_files", "replace_text", "replace_in_projects", "replace_batches", "restore_file", "move_files", "mark_format_only", "revert_changes", "undo_request", "graft_change", "manual_links",
		"list_trunks", "manage_trunk", "set_trunk_settings", "change_impact", "trunk_news", "changes_since",
		"list_chapters", "get_chapter", "set_chapter_title",
		"find_symbol", "search_symbols", "symbol_uses", "external_definition", "file_outline", "read_symbol", "symbol_calls",
		"line_history", "line_mentions", "why_code", "code_todos", "line_authors", "former_names", "code_size", "deleted_files", "hot_files", "path_authors", "path_intent", "path_owners", "what_was_tried", "check_codeowners", "simulate_zone", "check_config", "check_doc_links", "stale_docs", "project_languages", "related_files", "related_tests", "task_context", "text_history", "list_changes", "compare_changes", "get_change_patch", "compare_projects",
		"search_code", "search_changes", "saved_searches", "save_search", "delete_saved_search", "search_evolution", "set_search_goal", "sample_search_history",
		"where_is_change", "change_missing", "weakened_tests", "describe_change", "retire_agent_note", "delete_agent_note",
	}},
	{"issues", []string{
		"get_issue", "list_issues", "task_to_sub_issue", "list_issue_tasks", "check_issue_task", "queue_limits", "list_issue_views", "save_issue_view", "delete_issue_view", "cancel_issue_import", "list_assignees", "find_duplicates", "open_issue", "update_issue", "issue_templates", "issue_map", "search_issues", "issue_filters", "link_issue",
		"take_issue", "queue_update", "queue_history", "queue_pause", "queue_retry", "queue_order",
		"list_milestones", "get_milestone", "save_milestone", "order_milestone", "delete_milestone",
		"list_labels", "save_label", "add_org_labels", "delete_label", "merge_label", "project_trash", "org_trash",
		"upload_issue_image", "get_issue_image", "set_issue_estimates", "import_issues", "get_issue_import", "migrate_project", "get_migration", "change_migration",
		"export_issues", "issue_export_status", "upload_issue_archive", "issue_archive_status", "confirm_issue_archive",
		"list_recurring_issues", "create_recurring_issue", "set_recurring_issue", "delete_recurring_issue", "launch_recurring_issue", "bulk_issues", "triage_queue", "set_project_relation",
		"list_org_milestones", "save_org_milestone", "list_queue", "issue_history", "list_issue_types", "save_issue_type", "delete_issue_type",
		"create_plan", "plan_progress", "issue_cost", "issue_flow",
		"list_requests", "get_request", "mark_request_seen",
		"get_roadmap", "list_automations", "automation_log", "preview_automation", "create_automation", "set_automation", "delete_automation",
		"leave_request_file", "list_request_files", "read_request_file", "remove_request_file",
		"leave_request_proof", "read_request_proof", "remove_request_proof",
	}},
	{"conversacion", []string{
		"comment", "edit_comment", "delete_comment", "list_deleted_comments", "react", "list_citations",
		"list_discussions", "get_discussion", "open_discussion", "set_discussion", "edit_discussion_category",
		"label_discussion", "undo_issue_discussion", "search_discussions", "transfer_discussion", "import_discussions",
		"list_events", "list_notifications", "mark_notification", "mark_all_notifications", "set_subscription",
		"list_questions", "question_limits", "reply_templates", "save_reply_template", "delete_reply_template", "watch_project",
		"summary_requests", "read_for_summary", "conversation_summary", "publish_summary", "delete_summary", "request_summary",
		"new_comments", "unread_conversations", "mark_conversation_seen", "pinned_comment", "pin_comment", "remind_me",
		"conversation_participants",
		"list_subscriptions", "list_held_posts", "list_saved_for_later", "save_for_later",
	}},
	{"revision", []string{
		"waiting_for_me", "snooze_waiting", "list_proposals", "get_review", "answer_review", "review_proposal", "decline_review", "resolve_thread", "comment_cell",
		"propose_change", "merge_proposal", "rebase_proposal", "split_proposal", "list_suggestions", "apply_suggestions",
		"set_proposal_state", "set_proposal_reviewers", "set_proposal_assignees", "set_proposal_labels", "set_proposal_milestone", "set_proposal_dependencies", "backport_proposal", "contributing", "community_health", "awaiting_reply", "discussion_inactivity", "outside_queue", "close_outside",
		"list_review_requests", "request_review", "withdraw_review_request", "held_change", "withdraw_held_change",
		"get_review_settings", "set_review_settings", "suggest_reviewers", "list_viewed_files", "mark_files_viewed",
		"set_change_labels",
	}},
	{"verificacion", []string{
		"trunk_status", "verification_runs", "land_queue", "project_reliability", "review_metrics", "swarm_status", "org_work", "swarm_ready", "swarm_report", "mark_swarm_report_seen", "swarm_alerts", "cancel_verification", "list_checks", "check_history", "report_check",
		"list_tasks", "run_task", "cancel_task_run", "task_runs", "project_machines", "incidents", "update_incident", "red_projects", "why_red", "flaky_tests", "test_history", "path_failures", "list_cuts", "resolve_cut",
		"analysis_results", "follow_analysis", "set_analysis_threshold", "published_badges", "retire_badge", "triage_analysis_finding", "analysis_reports", "delete_analysis_report", "analysis_settings", "upload_analysis", "test_results",
		"dependencies", "triage_dependency_alert", "security_overview", "leaked_secrets", "set_secret_scanning", "revoke_leaked_token", "my_exposed_tokens", "revoke_exposed_token", "list_security_reports", "get_security_report", "reply_security_report",
	}},
	{"entregas", []string{
		"set_package_tag", "list_releases", "get_release", "release_notes", "release_note_settings", "next_release_version", "create_release", "publish_release", "update_release", "rebuild_release", "upload_release_file",
		"react_release", "open_release_discussion", "release_watch", "set_release_watch", "list_packages", "get_package",
		"list_environments", "list_org_environments", "check_deploy", "pending_deploy", "deployment_approvals", "deployment_metrics", "list_deployments", "get_deployment", "record_deployment",
		"set_deployment_status", "rollback_environment", "lock_environment", "unlock_environment", "get_site", "set_site", "disable_site", "list_markers", "manage_marker",
		"list_release_watches",
	}},
	{"wiki", []string{
		"wiki_search", "wiki_read", "wiki_write", "wiki_delete", "wiki_restore", "wiki_compare", "wiki_broken_links",
		"wiki_images", "wiki_upload_image", "wiki_backlinks", "wiki_changes", "set_wiki_editors",
		"wiki_update_links", "wiki_import", "wiki_export", "wiki_pin", "wiki_suggest", "wiki_suggestions", "wiki_suggestion_resolve", "set_wiki_suggestions",
	}},
	{"proyectos", []string{
		"create_project", "edit_project", "rename_project", "set_project_archived", "scheduled_deletion", "set_project_visibility", "set_project_template",
		"set_project_image", "remove_project_image", "derive_project", "list_forks", "project_presentation", "upstream_changes", "pull_upstream",
		"export_project", "project_exports", "project_stats_csv", "project_traffic", "copy_settings",
		"list_autolinks", "set_autolink", "delete_autolink",
		"list_webhooks", "webhook_event_types", "create_webhook", "ping_webhook", "webhook_deliveries", "redeliver_webhook", "update_webhook", "delete_webhook", "push_mirror", "list_apps",
		"list_project_templates", "create_project_from_template", "project_space", "project_space_cleanup",
		"list_freezes", "create_freeze", "end_freeze", "freeze_pass_request", "rule_history",
	}},
	{"organizacion", []string{
		"list_organizations", "org_rule_violations", "org_page", "edit_org_page", "set_org_image", "remove_org_image", "org_duties", "org_pulse", "org_community_health", "org_awaiting_reply", "org_contributions", "org_rules", "set_org_listing", "set_org_on_profile", "manage_design", "set_org_visibility", "list_members", "member_privileges", "list_teams", "get_team", "manage_team", "list_custom_roles", "access_report", "manage_invite_links", "org_token_access", "remove_org_token_access",
		"list_properties", "manage_property", "set_project_properties", "instance_accounts", "set_account_disabled", "instance_signin_notice", "set_instance_signin_notice", "instance_inactive_accounts", "disable_inactive_accounts", "set_inactive_accounts_policy", "instance_usage", "instance_limits", "set_instance_limit", "instance_health", "instance_alerts", "set_instance_alert", "instance_integrity", "start_instance_integrity", "instance_jobs", "instance_jobs_retry", "instance_mail_test", "instance_maintenance", "set_instance_maintenance", "instance_caps", "set_instance_caps", "instance_registration", "set_instance_registration", "instance_quotas", "set_instance_quota", "set_instance_org_plan", "instance_metering", "instance_audit_log", "instance_status_page", "set_instance_status_page", "open_service_incident", "update_service_incident", "instance_backups", "request_instance_backup", "instance_sites", "disable_instance_site", "instance_setup", "instance_account_limits", "reset_instance_account_limit", "instance_import_leftovers", "forget_import_leftover", "suspend_instance_account", "instance_app_reviews", "reject_app_listing", "withdraw_instance_app", "instance_organizations", "instance_support_report", "instance_announcement", "set_instance_announcement",
		"create_organization", "export_organization", "set_org_new_projects", "set_org_discussions_project", "org_announcement", "set_org_announcement",
		"audit_log", "security_summary", "compare_org_settings", "identity_status", "access_review", "retire_unused_access", "set_access_review_reminder", "remove_outside_collaborator", "leave_org", "leave_project", "manage_access_request",
	}},
	{"cuenta", []string{
		"account_first_steps", "my_profile", "edit_profile", "manage_profile_list", "my_sessions", "my_credential_uses", "close_session", "close_all_sessions",
		"my_blocks", "my_moderation", "my_standing", "set_block", "notification_settings", "set_notification_settings", "set_profile_photo", "remove_profile_photo",
		"my_code_watches", "watch_code", "watch_paths", "today_email", "api_usage",
		"get_token_usage", "report_token_usage", "delete_token_usage", "get_token_budget",
		"my_agents", "agent_activity", "agent_report", "pause_agent", "pause_all_agents", "halt_agents", "cut_agent_credentials", "my_limits", "my_consumption",
	}},
	{"comunidad", []string{
		"explore_projects", "explore_agents", "find_help_wanted", "find_starter_issues", "list_collections", "manage_collection",
		"list_topics", "follow_topic", "account_profile", "follow_account", "star_project", "list_starred", "public_lists",
		"project_badges", "project_contributors", "project_maintainers", "project_pulse",
		"account_work", "list_follows", "project_citation", "author_relations",
		"project_announcement", "set_project_announcement",
		"claim_task", "list_claims", "set_task_claims",
		"my_contributions",
		"offer_help", "list_help_offers", "answer_help_offer", "set_help_wanted", "recognize_help", "project_credits",
	}},
}

// destructiveTools son las que se anuncian con DestructiveHint: borran, sustituyen, cierran un acceso, publican hacia fuera o
// hacen algo que no se deshace. Las delete_*, remove_* y revert_* van todas (lo exige TestDestructivas), y también las que
// llaman a un DELETE, salvo las que solo retiran lo propio (lo exige TestAnotacionesSegunLasRutas).
var destructiveTools = map[string]bool{
	// borran
	"delete_agent_note": true, "delete_automation": true, "delete_autolink": true, "delete_comment": true, "delete_label": true, "delete_issue_type": true,
	"delete_milestone": true, "delete_recurring_issue": true, "delete_reply_template": true,
	"delete_analysis_report": true, "analysis_settings": true,
	"cancel_issue_import": true, "delete_issue_view": true, "set_package_tag": true,
	"delete_saved_search": true, "delete_token_usage": true, "delete_summary": true, "delete_webhook": true,
	"remove_org_image": true, "remove_project_image": true, "wiki_delete": true, "merge_label": true, "write_files": true, "replace_text": true, "replace_in_projects": true,
	// entre sus acciones está borrar, quitar o anular
	"move_files": true, "edit_discussion_category": true,
	"issue_filters": true, "recognize_help": true, "manage_collection": true, "manage_invite_links": true, "manage_profile_list": true,
	"manage_property": true, "update_release": true, "manage_marker": true,
	// cierran accesos, deshacen trabajo o no se pueden deshacer
	"set_instance_maintenance": true, "set_instance_caps": true,
	"set_instance_registration": true, "set_instance_quota": true, "set_instance_org_plan": true,
	"disable_instance_site": true, "reset_instance_account_limit": true, "forget_import_leftover": true, "suspend_instance_account": true, "reject_app_listing": true, "withdraw_instance_app": true, "set_instance_status_page": true, "open_service_incident": true, "update_service_incident": true, // lo ve todo el mundo
	"set_instance_announcement":  true, // lo ve todo el mundo
	"set_instance_limit":         true,
	"set_instance_alert":         true, // puede dejar a la instalación sin avisos
	"set_instance_signin_notice": true,
	"disable_inactive_accounts":  true, "set_inactive_accounts_policy": true, "set_account_disabled": true,
	"revoke_leaked_token": true, "revoke_exposed_token": true,
	"set_secret_scanning": true, // puede apagar algo que protege
	"close_session":       true, "close_all_sessions": true, "remove_org_token_access": true, "set_block": true, "remove_profile_photo": true, "revert_changes": true, "undo_request": true, "withdraw_held_change": true,
	"remove_request_file":   true,
	"remove_request_proof":  true,
	"confirm_issue_archive": true, "import_issues": true, "migrate_project": true, "graft_change": true,
	"create_release": true, "publish_release": true, "manage_trunk": true, "set_project_visibility": true, "bulk_issues": true, "set_project_relation": true,
	"cut_agent_credentials": true, "end_freeze": true, "halt_agents": true, "pause_agent": true, "pause_all_agents": true, "retire_unused_access": true,
	"remove_outside_collaborator": true, "leave_org": true, "leave_project": true, "manage_access_request": true,
	// quitan lo de otros o algo que protege, sustituyen lo que había, paran trabajo o mandan algo fuera
	"cancel_task_run": true, "cancel_verification": true, "change_migration": true,
	"close_outside": true, "copy_settings": true, "create_webhook": true, "describe_change": true, "disable_site": true,
	"instance_mail_test": true, "link_issue": true, "manage_design": true, "manage_team": true, "manual_links": true,
	"ping_webhook": true, "publish_summary": true, "push_mirror": true, "queue_pause": true, "redeliver_webhook": true,
	"restore_file": true, "set_chapter_title": true, "retire_badge": true, "rollback_environment": true, "set_analysis_threshold": true,
	"set_org_announcement": true, "set_org_image": true, "set_org_visibility": true,
	"set_profile_photo": true, "set_project_announcement": true, "set_project_archived": true, "set_project_image": true,
	"set_proposal_state": true, "set_site": true, "set_wiki_editors": true, "undo_issue_discussion": true,
	"update_webhook": true, "upload_release_file": true, "wiki_update_links": true, "wiki_write": true,
}

// idempotentTools son las que repetidas con lo mismo no cambian nada más: solo escriben con PUT o DELETE.
var idempotentTools = map[string]bool{
	"analysis_settings": true, "delete_analysis_report": true,
	"cancel_issue_import": true, "close_session": true, "decline_review": true, "delete_agent_note": true,
	"delete_autolink": true, "delete_automation": true, "delete_comment": true, "delete_issue_type": true,
	"delete_issue_view": true, "delete_label": true, "delete_milestone": true, "delete_recurring_issue": true,
	"delete_reply_template": true, "delete_saved_search": true, "delete_summary": true,
	"delete_token_usage": true, "delete_webhook": true, "describe_change": true, "disable_site": true,
	"discussion_inactivity": true, "end_freeze": true, "follow_account": true, "follow_analysis": true,
	"follow_topic": true, "forget_import_leftover": true, "label_discussion": true, "leave_org": true,
	"leave_project": true, "mark_files_viewed": true, "mark_format_only": true, "my_code_watches": true,
	"pin_comment": true, "publish_summary": true, "release_note_settings": true, "remove_org_image": true,
	"remove_org_token_access": true, "remove_outside_collaborator": true, "remove_profile_photo": true,
	"remove_project_image": true, "remove_request_file": true, "remove_request_proof": true, "rename_project": true, "reset_instance_account_limit": true, "resolve_thread": true,
	"retire_badge": true, "save_for_later": true, "scheduled_deletion": true, "set_access_review_reminder": true,
	"set_analysis_threshold": true, "set_block": true, "set_change_labels": true, "set_chapter_title": true,
	"set_help_wanted": true, "set_inactive_accounts_policy": true, "set_instance_alert": true,
	"set_instance_announcement": true, "set_instance_caps": true, "set_instance_limit": true,
	"set_instance_maintenance": true, "set_instance_org_plan": true, "set_instance_quota": true,
	"set_instance_registration": true, "set_instance_signin_notice": true, "set_instance_status_page": true,
	"set_issue_estimates": true, "set_org_announcement": true, "set_org_discussions_project": true, "set_org_image": true,
	"set_org_listing": true, "set_org_new_projects": true, "set_org_on_profile": true, "set_org_visibility": true,
	"set_package_tag": true, "set_profile_photo": true, "set_project_announcement": true, "set_project_archived": true,
	"set_project_image": true, "set_project_template": true, "set_project_visibility": true,
	"set_proposal_dependencies": true, "set_proposal_labels": true, "set_proposal_milestone": true,
	"set_release_watch": true, "set_review_settings": true, "set_secret_scanning": true, "set_search_goal": true, "set_site": true,
	"set_subscription": true, "set_wiki_editors": true, "set_wiki_suggestions": true, "star_project": true,
	"today_email": true, "undo_issue_discussion": true, "watch_paths": true, "watch_project": true, "wiki_delete": true,
	"wiki_pin": true, "withdraw_question": true, "withdraw_review_request": true,
}

// openWorldTools mandan o traen algo de fuera de jighub, o lanzan algo en una máquina.
var openWorldTools = map[string]bool{
	"create_webhook": true, "import_issues": true, "instance_mail_test": true, "migrate_project": true,
	"ping_webhook": true, "push_mirror": true, "redeliver_webhook": true, "run_task": true, "set_site": true,
	"update_webhook": true,
}

// registeredTools guarda, de cada herramienta que pasó por addContent, si es de lectura. El SDK no deja preguntarle al
// servidor qué tiene.
var registeredTools sync.Map // nombre → bool

// toolFilter es lo que pide una conexión. El valor cero lo anuncia todo.
type toolFilter struct {
	only     map[string]bool // herramientas de los conjuntos pedidos; nil: todas
	readOnly bool
	sets     string // los conjuntos pedidos y si es de solo lectura, siempre escritos igual: dos filtros iguales dan el mismo
}

// parseToolFilter lee ?toolsets= y ?readonly=. El error se le enseña tal cual a quien conecta.
func parseToolFilter(q url.Values) (toolFilter, error) {
	var f toolFilter
	switch v := q.Get("readonly"); v {
	case "", "0", "false":
	case "1", "true":
		f.readOnly = true
	default:
		return f, fmt.Errorf("readonly se escribe 1 o 0, no «%.40s»", v)
	}
	if f.readOnly {
		f.sets = "ro"
	}
	if !q.Has("toolsets") {
		return f, nil
	}
	var asked []string
	for _, v := range q["toolsets"] {
		for _, name := range strings.Split(v, ",") {
			if name = strings.TrimSpace(name); name != "" {
				asked = append(asked, name)
			}
		}
	}
	all := strings.Join(ToolsetNames(), ", ")
	if len(asked) == 0 {
		return f, fmt.Errorf("toolsets está vacío. Conjuntos: %s", all)
	}
	for _, name := range asked {
		if name != basicToolset && !slices.Contains(ToolsetNames(), name) {
			return f, fmt.Errorf("no existe el conjunto «%.40s». Conjuntos: %s", name, all)
		}
	}
	f.only = map[string]bool{}
	for _, t := range toolsets {
		if t.name != basicToolset && !slices.Contains(asked, t.name) {
			continue
		}
		f.sets += "," + t.name
		for _, name := range t.tools {
			f.only[name] = true
		}
	}
	return f, nil
}

// ToolsetNames son los conjuntos que se pueden pedir en ?toolsets=; el básico va siempre y no hace falta pedirlo.
func ToolsetNames() []string {
	var names []string
	for _, t := range toolsets {
		if t.name != basicToolset {
			names = append(names, t.name)
		}
	}
	return names
}

func (f toolFilter) filtered() bool { return f.only != nil || f.readOnly }

// allows dice si la conexión lleva una herramienta ya registrada.
func (f toolFilter) allows(name string) bool {
	readOnly, ok := registeredTools.Load(name)
	return ok && (f.only == nil || f.only[name]) && (!f.readOnly || readOnly.(bool))
}

// apply quita del servidor lo que la conexión no pidió: ni se anuncia ni se puede llamar. Va después de register.
func (f toolFilter) apply(srv *mcp.Server) {
	if !f.filtered() {
		return
	}
	var out []string
	registeredTools.Range(func(name, _ any) bool {
		if !f.allows(name.(string)) {
			out = append(out, name.(string))
		}
		return true
	})
	srv.RemoveTools(out...)
}
