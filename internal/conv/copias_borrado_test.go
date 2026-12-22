package conv_test

// Qué alcanza «eliminar para siempre», tabla por tabla. Lee las migraciones, sin base: falla con una tabla nueva que guarde
// texto y no esté clasificada, con una entrada que ya no tiene tabla y con una consulta de limpieza que ya no existe. Solo mira
// tablas: una columna de texto nueva en una tabla ya clasificada hay que pensarla a mano.

import (
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"jighub/migrations"
)

// purgeReaches son las tablas con el texto de la conversación o una copia suya, y las consultas que lo quitan.
var purgeReaches = map[string]string{
	"conv_comments":      "PurgeComment EmptyDeletedBody",
	"conv_revisions":     "PurgeRevision DeleteRevisionsOfComment",
	"conv_reactions":     "DeleteReactionsOfComment",
	"conv_events":        "SetEventData",
	"conv_notices":       "ScrubCommentNotices ClearIssueNoticeExcerpts",
	"notifications":      "ScrubCommentInbox ScrubProposalTitleNotices ScrubProposalMotiveNotices ScrubRevertedNotices",
	"events":             "ScrubCommentEvents ScrubProposalTitleEvents ScrubProposalMotiveEvents ScrubRevertedEvents",
	"webhook_deliveries": "ScrubCommentDeliveries ScrubIssueTitleDeliveries ScrubSubjectTitleDeliveries ScrubProposalTitleDeliveries ScrubProposalSubjectTitleDeliveries ScrubProposalMotiveDeliveries ScrubRevertedDeliveries",
	"trunk_index":        "ScrubProposalMotiveIndex SetTrunkMotive",
	"releases":           "ScrubProposalMotiveReleases",
	"reputation_marks":   "ScrubProposalTitleMarks",
}

// purgeLeaves son las tablas con texto escrito por personas que eliminar no alcanza, cada una con su porqué.
var purgeLeaves = map[string]string{
	"issues":             "título vigente: se cambia, no se elimina; los anteriores están en conv_events",
	"proposals":          "título vigente: se cambia, no se elimina; los anteriores están en conv_events",
	"discussions":        "título, que no se edita; convertir en issue lo copia junto a la descripción a un issue que vive aparte",
	"proposal_revisions": "nota de cada versión: no es conversación ni tiene vía de eliminar",
	"proposal_changes":   "código de la propuesta: se borra desde Ajustes → Espacio",
	"land_reviews":       "reseña de un @N: sin vía de eliminar",
	"review_requests":    "nota de quien pide la revisión: sin vía de eliminar",
	"board_items":        "borradores de tablero: texto propio del tablero",
	"board_values":       "campos de texto de un tablero",
	"incident_notes":     "notas de un incidente: su autora borra la suya; eliminar para siempre no pasa por ellas",
	"migration_notes":    "notas de una migración: sin vía de eliminar",
	"pull_imports":       "título del pull request en su origen",
	"reports":            "lo que escribe quien reporta; target_label puede llevar el título de una discusión",
	"appeals":            "lo que escribe quien apela",
	"conv_moderation":    "motivo de quien modera",
	"sanctions":          "nota de quien sanciona",
}

// noConversationText son las tablas cuyas columnas de texto no llevan conversación ni copias de ella: ids, estados, nombres,
// ajustes, credenciales, código indexado y fichas de cuentas y proyectos. Antes de añadir una aquí: ¿se escribe en ella un
// cuerpo, un extracto, un título o el motivo de un @N?
var noConversationText = strings.Fields(`
	account_emails account_suspensions api_tokens audit_events auth_ceremonies auth_throttle avatars blame_cache board_fields
	board_iterations board_options board_rules board_views boards change_authorship change_check_history change_checks
	change_marks code_file collections event_marks land_check_skips mail_suppressed trunk_counts conv_links conv_refs conv_subscriptions deleted_backups device_code_attempts device_codes
	discussion_categories discussion_poll_options dpop_proofs email_authorship_optouts email_codes email_confirmations
	file_views former_security_addresses identities imported_authors instance_settings interaction_limits invoices
	issue_assignees issue_blocks issue_import_comments issue_imports issue_land_links issue_parents issue_transfers
	jig_name_links jig_pending_closes jig_visibility_turns known_devices label_applications labels login_alerts mail_retries migration_steps
	migrations milestones moderation_actions muted_agents notification_prefs oauth_apps oauth_codes oauth_grants oauth_org_apps oauth_tokens
	org_blocks org_domains org_invitations org_member_invites org_members org_quota_overrides org_subscriptions organizations
	path_current path_touch plans profile_design_images profile_designs profile_links profile_status project_blocks
	project_conduct project_covers project_deploy_keys project_facets project_gallery project_import_authors project_imports
	project_interaction project_lists project_mirror_runs project_mirrors project_reservations project_roles
	project_subscriptions projects proposal_checks proposal_trunks pull_import_comments purge_requests recovery_codes
	release_assets release_attachments release_downloads reputation runners saved_replies scim_bajas scim_resources scim_tokens
	second_factor_challenges security_mails sessions signing_keys source_commits sponsor_profiles sponsor_tiers sponsorships
	sso_connections sso_saml_assertions storage_alerts symbol_def symbol_file teams terms_acceptances text_writes topic_info
	trunk_owners trunk_settings trust_policies trust_token_uses upstream_pulls user_handles user_totp users verify_runs
	webauthn_credentials webhooks`)

func TestTodaTablaConTextoEstaClasificadaFrenteALaPurga(t *testing.T) {
	tables := textTables(t)
	for name := range tables {
		n := 0
		if _, ok := purgeReaches[name]; ok {
			n++
		}
		if _, ok := purgeLeaves[name]; ok {
			n++
		}
		if slices.Contains(noConversationText, name) {
			n++
		}
		if n != 1 {
			t.Errorf("la tabla %s guarda texto y está en %d listas de copias_borrado_test.go: si puede llevar texto de la conversación, «eliminar para siempre» lo quita (purgeReaches) o se dice por qué no (purgeLeaves)", name, n)
		}
	}
	listed := slices.Clone(noConversationText)
	for name := range purgeLeaves {
		listed = append(listed, name)
	}
	queries := readQueries(t, filepath.Join("..", "store", "queries"))
	for name, scrubbers := range purgeReaches {
		listed = append(listed, name)
		word := regexp.MustCompile(`\b` + name + `\b`)
		for _, q := range strings.Fields(scrubbers) {
			if !word.MatchString(queries[q]) {
				t.Errorf("%s: la consulta %s ya no existe o no toca la tabla", name, q)
			}
		}
	}
	for _, name := range listed {
		if !tables[name] {
			t.Errorf("%s está clasificada y ya no es una tabla con texto", name)
		}
	}
}

// textTables son las tablas que, tras aplicar las migraciones en orden, tienen alguna columna de texto.
func textTables(t *testing.T) map[string]bool {
	t.Helper()
	const textType = `(?:text|jsonb|json|bytea|varchar|character|citext)\b`
	var (
		comment = regexp.MustCompile(`--[^\n]*`)
		create  = regexp.MustCompile(`(?i)\bCREATE\s+(?:UNLOGGED\s+)?TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?(\w+)\s*\(`)
		alter   = regexp.MustCompile(`(?i)\bALTER\s+TABLE\s+(?:IF\s+EXISTS\s+)?(?:ONLY\s+)?(\w+)\s+([^;]*)`)
		drop    = regexp.MustCompile(`(?i)\bDROP\s+TABLE\s+(?:IF\s+EXISTS\s+)?([\w\s,]+)`)
		rename  = regexp.MustCompile(`(?i)^RENAME\s+TO\s+(\w+)`)
		added   = regexp.MustCompile(`(?i)ADD\s+(?:COLUMN\s+)?(?:IF\s+NOT\s+EXISTS\s+)?(\w+)\s+` + textType)
		column  = regexp.MustCompile(`(?i)(?:^|,)\s*\w+\s+` + textType)
		word    = regexp.MustCompile(`\w+`)
	)
	names, err := fs.Glob(migrations.FS, "*.sql")
	if err != nil || len(names) == 0 {
		t.Fatalf("sin migraciones: %v", err)
	}
	slices.Sort(names)
	tables := map[string]bool{}
	for _, file := range names {
		raw, err := fs.ReadFile(migrations.FS, file)
		if err != nil {
			t.Fatal(err)
		}
		up, _, _ := strings.Cut(string(raw), "-- +goose Down")
		up = comment.ReplaceAllString(up, "")
		type step struct {
			at    int
			apply func()
		}
		var steps []step
		for _, m := range create.FindAllStringSubmatchIndex(up, -1) {
			name, body := up[m[2]:m[3]], topLevel(up[m[1]:])
			steps = append(steps, step{m[0], func() { tables[name] = tables[name] || column.MatchString(body) }})
		}
		for _, m := range alter.FindAllStringSubmatchIndex(up, -1) {
			name, rest := up[m[2]:m[3]], up[m[4]:m[5]]
			steps = append(steps, step{m[0], func() {
				if r := rename.FindStringSubmatch(rest); r != nil {
					tables[r[1]] = tables[name]
					delete(tables, name)
				} else if added.MatchString(rest) {
					tables[name] = true
				}
			}})
		}
		for _, m := range drop.FindAllStringSubmatchIndex(up, -1) {
			list := up[m[2]:m[3]]
			steps = append(steps, step{m[0], func() {
				for _, name := range word.FindAllString(list, -1) {
					delete(tables, name)
				}
			}})
		}
		slices.SortFunc(steps, func(a, b step) int { return a.at - b.at })
		for _, s := range steps {
			s.apply()
		}
	}
	for name, has := range tables {
		if !has {
			delete(tables, name)
		}
	}
	return tables
}

// topLevel es el cuerpo de un CREATE TABLE (s empieza tras su paréntesis) sin lo que va entre paréntesis ni entre comillas,
// para que solo queden sus columnas separadas por comas.
func topLevel(s string) string {
	var out strings.Builder
	depth, quoted := 1, false
	for _, c := range s {
		switch {
		case c == '\'':
			quoted = !quoted
		case quoted:
		case c == '(' || c == '[':
			depth++
		case c == ')' || c == ']':
			depth--
			if depth == 0 {
				return out.String()
			}
		case depth == 1:
			out.WriteRune(c)
		}
	}
	return out.String()
}
