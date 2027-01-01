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
	"conv_comments":      "PurgeComment EmptyDeletedBody ReplaceCopiedBody",
	"conv_revisions":     "PurgeRevision DeleteRevisionsOfComment ReplaceCopiedRevision",
	"conv_reactions":     "DeleteReactionsOfComment",
	"issue_images":       "DeleteImagesOfComment DeleteUnnamedImages DeleteIssueImage",
	"conv_events":        "SetEventData ScrubReviewEvents",
	"conv_notices":       "ScrubCommentNotices ClearIssueNoticeExcerpts ScrubReviewNotices",
	"land_reviews":       "PurgeReviewBody PurgeReviewResolution",
	"notifications":      "ScrubCommentInbox ScrubProposalTitleNotices ScrubProposalMotiveNotices ScrubRevertedNotices",
	"events":             "ScrubCommentEvents ScrubProposalTitleEvents ScrubProposalMotiveEvents ScrubRevertedEvents",
	"webhook_deliveries": "ScrubCommentDeliveries ScrubIssueTitleDeliveries ScrubSubjectTitleDeliveries ScrubProposalTitleDeliveries ScrubProposalSubjectTitleDeliveries ScrubProposalMotiveDeliveries ScrubRevertedDeliveries",
	"trunk_index":        "ScrubProposalMotiveIndex SetTrunkMotive",
	"releases":           "ScrubProposalMotiveReleases",
	"reputation_marks":   "ScrubProposalTitleMarks",
	// El título de un lote de reemplazo es el de sus propuestas.
	"replace_batch_items": "ScrubProposalTitleBatches",
	// Convertir un issue en discusión copia su título: eliminar ese título anterior lo quita también aquí. El título propio de
	// una discusión se cambia por la API y el anterior se pisa, sin historial que eliminar.
	"discussions": "ScrubDiscussionIssueTitle ScrubTransferredDiscussionIssueTitle",
}

// purgeTriggers son las que limpia la propia base al eliminar, con los disparadores de estas funciones (en las migraciones).
var purgeTriggers = map[string]string{
	// El resumen que escribió un agente pierde su texto si lo resumido se borra, se oculta o se elimina.
	"conversation_summaries": "jighub_resumen_retirar",
	// De una página borrada no queda la fila; la vigente conserva su título y su dirección, que se cambian editándola.
	"wiki_pages":     "jighub_wiki_purga_pagina",
	"wiki_revisions": "jighub_wiki_purga_pagina jighub_wiki_olvida_version",
	"wiki_aliases":   "jighub_wiki_purga_pagina jighub_wiki_olvida_version",
	// Las sugerencias llevan copias del texto de su página: eliminar texto de ella las borra.
	"wiki_suggestions": "jighub_wiki_sugerencias_purga",
	"issue_search":     "jighub_issue_search",
}

// purgeLeaves son las tablas con texto escrito por personas que eliminar no alcanza, cada una con su porqué.
var purgeLeaves = map[string]string{
	"agent_land_scope":         "nombre del agente, proyecto y hora: dónde mirar para sus topes; nada de conversación, y se va con el proyecto",
	"agent_unindexed_lands":    "nombre del agente, proyecto, @N, número de archivos y hora, para sus topes; nada de conversación, y se va con el proyecto",
	"takedowns":                "motivo de la retirada, apelación y respuesta: de quien modera y de quien apela, no conversación; no copia el texto oculto y se va con la cuenta, el proyecto o la organización",
	"help_offers":              "lo que alguien le escribió a quien mantiene para ofrecerse, y su respuesta: no es conversación ni se copia a ningún sitio, y se va con la cuenta o el proyecto",
	"held_contributions":       "cola de primera contribución: lo que no llegó a publicarse, así que no está en la conversación ni se copió a ningún sitio; aprobado se vacía, y se va con la cuenta o el proyecto",
	"api_idempotency_keys":     "lo contestado a un envío con Idempotency-Key, cifrado; solo lo recibe quien lo envió, repitiéndolo, y caduca solo (10 minutos; un envío de archivos, un día)",
	"quarantine_stash":         "lo que la cuarentena aparta tras un respaldo: vuelve solo si su comentario no se eliminó entretanto (restoreStash) y se borra al volver a eliminar (applyPurge)",
	"analysis_finding":         "mensaje, regla y ruta de un informe de análisis que envió una herramienta; nada de conversación, y se borra con su informe",
	"test_case":                "nombre, archivo, mensaje y traza de una prueba de un informe JUnit que envió una herramienta; nada de conversación, y se borra con su informe",
	"analysis_proposal_report": "lo que dijo una herramienta sobre los archivos de una versión de propuesta; nada de conversación, y se borra con la versión siguiente o con la propuesta",
	"analysis_dismissal":       "motivo de quien descarta un resultado de análisis: no es conversación ni tiene vía de eliminar",
	"issue_file_imports":       "de dónde dice venir un archivo subido (instalación, proyecto y quién lo exportó) y qué tipos de issue nombra que aquí no hay; nada de conversación",
	"issue_import_people":      "nombres del origen y a qué cuenta corresponden; nada de conversación",
	"issue_exports":            "la fila no guarda texto; su archivo sí, y lo caducan los disparadores de 20261231471000 al borrar, ocultar o eliminar (internal/issueexport)",
	"project_exports":          "la fila no guarda texto de nadie (estado, error y lo que se recortó); su archivo sí, y lo caducan los disparadores de 20261231656000 al borrar, ocultar o eliminar (internal/projectexport)",
	"issues":                   "título vigente: se cambia, no se elimina; los anteriores están en conv_events",
	"issue_filters":            "nombre y búsqueda que escribe una persona: los borra su dueña y, los compartidos, quien tiene triaje",
	"proposals":                "título vigente: se cambia, no se elimina; los anteriores están en conv_events",
	"proposal_revisions":       "nota de cada versión: no es conversación ni tiene vía de eliminar",
	"proposal_changes":         "código de la propuesta: se borra desde Ajustes → Espacio",
	"proposal_verdicts":        "motivo corto de quien descarta un veredicto; el resumen es un comentario de la conversación y se elimina como cualquiera",
	"review_requests":          "nota de quien pide la revisión: sin vía de eliminar",
	"org_announcements":        "aviso corto de la organización para sus miembros: lo cambian y lo quitan sus dueños; no es conversación",
	"project_announcements":    "anuncio corto del proyecto: lo cambia y lo quita quien lo mantiene; no es conversación",
	"org_member_readmes":       "presentación para miembros: texto de la organización, que cambian y quitan sus dueños",
	"trash_entries":            "copia de lo que un agente quitó y puede restaurarse (textos propios de etiquetas, hitos, reglas y plantillas): no es conversación; una persona lo elimina para siempre",
	"issue_queue":              "nombre del agente que lo tiene, motivo corto de quien lo suelta y su estado de trabajo en líneas cortas (hecho, falta, dónde): no es conversación; se pisa al volver a tomarlo y se borra al soltar y al cerrar el issue",
	"issue_queue_settings":     "motivo corto de quien pausa el reparto de la cola: no es conversación ni copia de ella; se borra al reanudar y con el proyecto",
	"issue_queue_done":         "nombre del agente con que se tenía la tarea al terminarla: no es conversación ni copia de ella; al borrar la cuenta se firma sin su nombre y se borra con el issue",
	"issue_queue_attempts":     "qué intentó, por qué no salió y, en un relevo, qué falta y dónde iba: líneas cortas de quien tuvo un issue de la cola; no es conversación ni copia de ella; quien tiene los ajustes del proyecto las borra (EraseAttempt) y se borran con el issue",
	"agent_queue_rules":        "nombres de etiquetas y de carpetas que limitan lo que un agente toma de las colas: no es texto de nadie ni conversación",
	"issue_queue_closed":       "lo que pedía saber y las carpetas de un issue de la cola que cerró un cambio: no es texto de nadie ni conversación; se borra al reabrirlo y con el issue",
	"issue_queue_askers":       "nombre de agente, capacidades y carpetas que declaró al pedir de la cola: no es conversación; se borra al día",
	"agent_hours":              "zona horaria, días y horas de un agente: no es texto de nadie ni conversación",
	"agent_trunks":             "nombres de troncos donde puede entrar un agente: no es texto de nadie ni conversación",
	"agent_questions":          "pregunta corta de un agente y la respuesta de una persona: no son conversación; quien tiene los ajustes del proyecto la borra con sus avisos (issues.EraseQuestion) y todas se borran con el proyecto",
	"incident_notes":           "notas de un incidente: su autora borra la suya; eliminar para siempre no pasa por ellas",
	"migration_notes":          "notas de una migración: sin vía de eliminar",
	"project_upload_excluded":  "rutas y motivos, recortados, de los archivos que la subida del código dejó fuera; los manda el programa de quien puede ajustar el proyecto: no son conversación ni se copian de ella ni a otro sitio, y se van con el proyecto",
	"pull_imports":             "título del pull request en su origen",
	"reports":                  "lo que escribe quien reporta; target_label puede llevar el título de una discusión",
	"appeals":                  "lo que escribe quien apela",
	"conv_moderation":          "motivo de quien modera",
	"sanctions":                "nota de quien sanciona",
	"deployments":              "nota de quien pide el despliegue y de quien lo cierra o rechaza: no es conversación ni tiene vía de eliminar; la web, la API y los avisos no la copian fuera",
	"deployment_events":        "la misma nota, en cada cambio de estado del despliegue",
	"task_runs":                "parámetros, por qué acabó y salida de una tarea: lo que escribió una orden; se borra sola a los 90 días",
	"task_run_log":             "registro de una tarea: lo que escribió una orden; se borra con su ejecución",
	"task_run_files":           "rutas de los archivos que dejó una tarea: se borran a los 14 días",
	"deps_alert":               "nota de quien descarta un fallo conocido: no es conversación ni tiene vía de eliminar; lo demás viene del catálogo público",
	"trunk_notes":              "copia recortada de las notas largas que jig guarda de cada @N y no reescribe; jighub no escribe en ellas títulos ni conversación; cae con su fila del índice del tronco",
	"release_watches":          "quién pidió aviso de versiones o marcadores: proyecto, persona y nombre; cae con el proyecto o la cuenta",
	"security_reports":         "reporte de seguridad privado y su aviso: no son conversación; quien mantiene borra el reporte entero, de verdad",
	"security_report_messages": "mensajes privados de un reporte de seguridad: se borran con él",
	"chapter_titles":           "título de capítulo (hasta 80 caracteres por idioma) que escribe aparte quien puede entrar cambios; no copia texto de la conversación y se quita con jh capitulo titular --quitar",
	"wiki_images":              "imágenes de la wiki y su nombre: no son conversación; se borran de verdad desde la wiki",
	"request_files":            "nombre de lo que se dejó en un pedido y de quien lo dejó: no es conversación; una persona lo borra de verdad, con sus versiones, y cae con el proyecto",
	"request_file_versions":    "contenido de cada versión de un archivo dejado en un pedido: no es conversación ni copia de ella; se borra con su archivo",
	"request_proofs":           "prueba de un pedido (qué cambia, enlace y pies de capturas): la escribe quien entrega, no es conversación ni copia de ella; una persona la borra de verdad, con sus versiones, y cae con el proyecto",
	"project_sites":            "motivo del apagado de un sitio web, que escribe la administración: no es conversación",
	"recurring_issues":         "título, texto y tareas de un plan que una persona deja escritos para repetirlos, y nombres de responsables y de capacidades: no son copia de la conversación; se quitan borrando la repetición",
	"freeze_windows":           "motivo que escribe quien pone una ventana de congelación, y nombre del tronco: no es conversación ni copia de ella y no tiene vía de eliminar; se copia a la auditoría y, donde jig la aplica, a jig; cae con su proyecto",
	"freeze_passes":            "motivo que escribe quien se salta una ventana de congelación: no es conversación ni tiene vía de eliminar; se copia a la auditoría; cae con su ventana",
	"swarm_notes":              "nota corta que un agente o una persona deja para los que vengan después: no es conversación ni copia de ella; tiene su propio borrado, caduca y se va con el proyecto",
	"agent_errands":            "recado corto de una persona a un agente: no es conversación ni copia de ella; quien lo mandó o gestiona el proyecto lo borra, caduca y se va con el proyecto",
	"issue_queue_hints":        "talla, nivel, carpetas y lo que pide saber una tarea de un plan, para cuando entre en la cola: no es conversación ni copia de ella; se borra al entrar y con el issue",
	"issue_plan_pauses":        "motivo corto de quien pausa un plan: no es conversación ni copia de ella; se borra al reanudar y con el issue",
	"agent_progress":           "línea corta de en qué va un agente: no es conversación ni copia de ella; la sustituye la siguiente, caduca sola y se va con el proyecto",
	"incident_issues":          "qué issue de la cola es cada incidente y el nombre de su tronco: no es conversación ni copia de ella; cae con el proyecto",
	"incident_owners":          "nombre en jig de quien tiene un incidente: no es conversación ni copia de ella; se va al soltarlo, con la cuenta o con el proyecto",
	"queue_breaker_stops":      "nombre del agente frenado por reversiones: no es conversación ni copia de ella; cae con el proyecto",
}

// noConversationText son las tablas cuyas columnas de texto no llevan conversación ni copias de ella: ids, estados, nombres,
// ajustes, credenciales, código indexado y fichas de cuentas y proyectos. Antes de añadir una aquí: ¿se escribe en ella un
// cuerpo, un extracto, un título o el motivo de un @N?
//
// status_subscribers y status_subscription_requests: la dirección de correo de quien se apunta al estado del servicio y la
// huella SHA-256 de su enlace. topic_follows: el nombre del tema que sigue una cuenta, solo para ella. account_imports y
// account_import_repos: de dónde se trae (proveedor, servidor, cuenta y rutas), el token cifrado, la ficha de cada repositorio
// en su origen (nombre y descripción) y en qué va o por qué falló el traslado. org_properties y project_property_values:
// nombres y valores de las propiedades de un proyecto, ajustes que cambian o quitan sus responsables. org_custom_roles: nombre
// de un rol propio y los permisos que suma, que cambian o quitan los dueños. org_new_project_settings:
// visibilidad y juego de etiquetas. agent_transfers: en qué quedó un traspaso. installation_keys: nombres y claves cifradas
// de la instalación. org_agent_ceiling: un nombre de rol. project_deletions: el identificador en jig y por qué falló un
// borrado. proposal_settings: reglas de ruta y etiqueta. api_usage: patrón de ruta y cuántas peticiones, nunca la dirección pedida.
//
// leaked_secrets: regla, ruta y línea del código, nombres en jig de agente y persona, estado (marcar no admite nota) y una huella
// HMAC; del valor, como mucho el prefijo público y los cuatro últimos caracteres (claves.Match.Hint). secret_scan_state: hasta
// dónde se revisó y lo que se saltó, con rutas del código. project_import_writes: nombre e identificador del proyecto en jig, y
// en `kept` una de las frases fijas de onboarding, sin el detalle del error. audit_streams: ajustes del destino, credenciales
// cifradas, y en last_error el código de respuesta o el error de red, nunca el cuerpo que devuelve el receptor.
// code_searches: la consulta que una persona guardó para sí y por qué proyecto va su repaso. user_issue_views: nombre y
// búsqueda de issues que una cuenta guardó para sí.
// proposal_auto_merges: la huella SHA-256 del título que vio quien pidió la unión y, si la pidió una aplicación, el alcance de su
// credencial (permisos e ids). proposal_held_merges:
// el número de la aprobación, el nombre del tronco, ids y el alcance de la credencial con la que se unió. proposal_backports: el
// nombre del tronco de destino, el estado, el porqué de jig o de jighub y el alcance de la credencial. traffic_items: rutas
// de páginas y dominios de procedencia contados (internal/trafico), se borran a los 14 días. issue_filter_alerts: números de
// issue ya avisados y el alcance del token con que se encendió (clase, permisos e ids).
// client_versions: con qué versión de jh y de jig entra cada cuenta.
// org_former_members: rol, equipos y proyectos de quien se quitó, para devolvérselos. token_sightings: prefijo y clase de sitio
// de un secreto visto, sin el texto. jigd_cortes y jigd_emitidos: a quién y a qué proyectos llega o deja de llegar un token.
// land_diary_cursor y trunk_index_state: hasta dónde leyó jighub cada tronco. project_text: cuántos bytes de texto puso cada
// cuenta. release_notices_pending y release_fixes_pending: etiqueta de la versión, número de issue y ruta de la página.
// request_undos y request_undo_steps: la tarea de jig o el número de issue, el motivo que escribió quien lo pidió (el mismo que
// queda en la historia de jig, que no se purga) y lo que contestó jig al pararse. waiting_snoozes: de lo que se dejó para
// después, su clase, proyecto e identificador (número, ruta de aprobación o id).
var noConversationText = strings.Fields(`
	path_intents project_halts stall_alerts stall_watch
	analysis_alerted analysis_coverage analysis_dismissal_cause analysis_report analysis_settings analysis_threshold project_badge project_badge_key test_report
	closed_account_marks code_search_state code_watches help_credits org_links project_estimates proposal_assignees token_budgets
	account_emails account_suspensions api_tokens app_installations app_listings app_screenshots app_withdrawals audit_events audit_streams auth_ceremonies auth_throttle automation_rules automation_runs avatars
	blame_cache move_diff_cache change_authorship change_check_history change_checks
	change_marks collections event_marks land_check_skips land_clashes mail_suppressed purged_log trunk_counts conv_links conv_refs conv_subscriptions deleted_backups deps_file deps_package deps_state device_code_attempts device_codes
	discussion_categories discussion_import_comments discussion_imports discussion_poll_options discussion_transfers dpop_proofs email_authorship_optouts email_codes email_confirmations environments
	file_views former_security_addresses identities imported_authors instance_settings interaction_limits invoices
	issue_assignees issue_blocks issue_cross_links issue_import_comments issue_imports issue_land_links issue_parent_history issue_parents issue_transfers
	jig_name_links jig_pending_closes jig_visibility_turns issue_types known_devices label_applications label_merges labels login_alerts mail_retries migration_steps
	migrations milestones moderation_actions muted_agents notification_prefs oauth_apps oauth_codes oauth_grants oauth_org_apps oauth_tokens osv_affected osv_sync
	org_autolinks org_blocks org_contacts org_design_images org_designs org_domains org_duties org_images org_interaction_limits org_invitations org_member_invites org_member_privileges org_members org_networks org_quota_overrides org_rules org_subscriptions org_usage_days organizations
	leaked_secrets path_current path_touch path_watches plans profile_design_images profile_designs profile_links profile_status project_blocks push_devices
	project_access_requests project_autolinks project_conduct project_covers project_deploy_keys project_facets project_gallery project_import_authors project_import_writes project_imports
	project_interaction project_lists project_mirror_runs project_mirrors project_push_mirrors project_redirects project_reservations project_roles renamed_names
	project_subscriptions project_transfer_requests projects proposal_auto_merges proposal_backports proposal_checks proposal_file_views proposal_held_merges proposal_trunks pull_import_comments purge_requests recovery_codes
	package_blobs package_files package_fixed_tags package_manifest_uses package_numbers package_pending_blobs package_tags package_versions packages release_assets release_attachments release_downloads release_note_settings reputation runners saved_replies shared_replies scim_bajas scim_resources scim_tokens
	second_factor_challenges secret_scan_state security_mails sessions signing_keys source_commits sponsor_profiles sponsor_tiers sponsorships
	sso_connections sso_group_rules sso_saml_assertions sso_token_authorizations storage_alerts symbol_def symbol_file task_accepts task_marks task_secrets team_join_requests teams terms_acceptances text_writes topic_info
	conversation_pins conversation_summary_requests conversation_visits traffic_items trunk_owners trunk_settings trust_policies trust_token_uses upstream_pulls user_handles user_totp users verify_runs
	webauthn_credentials webhooks
	service_incidents service_incident_updates instance_announcement
	account_import_repos account_imports api_usage org_access_requests org_custom_roles org_new_project_settings org_properties project_property_values
	status_subscribers status_subscription_requests topic_follows agent_token_usage code_searches user_issue_views
	agent_transfers installation_keys org_agent_ceiling project_deletions proposal_settings client_versions issue_filter_alerts
	org_former_members token_sightings jigd_cortes jigd_emitidos
	gallery_topics
	land_diary_cursor trunk_index_state project_text release_notices_pending release_fixes_pending request_undos request_undo_steps
	waiting_snoozes`)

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
		if _, ok := purgeTriggers[name]; ok {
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
	sql := migrationsUp(t)
	for name, functions := range purgeTriggers {
		listed = append(listed, name)
		for _, f := range strings.Fields(functions) {
			_, body, found := strings.Cut(sql, "FUNCTION "+f+"()")
			body, _, _ = strings.Cut(body, "END $$;")
			if !found || !regexp.MustCompile(`\b`+name+`\b`).MatchString(body) || !strings.Contains(sql, "EXECUTE FUNCTION "+f+"()") {
				t.Errorf("%s: la función %s ya no existe, no toca la tabla o ningún disparador la llama", name, f)
			}
		}
	}
	for _, name := range listed {
		if !tables[name] {
			t.Errorf("%s está clasificada y ya no es una tabla con texto", name)
		}
	}
}

// migrationsUp es el SQL de subida de todas las migraciones, en orden y sin comentarios.
func migrationsUp(t *testing.T) string {
	t.Helper()
	names, err := fs.Glob(migrations.FS, "*.sql")
	if err != nil || len(names) == 0 {
		t.Fatalf("sin migraciones: %v", err)
	}
	slices.Sort(names)
	comment := regexp.MustCompile(`--[^\n]*`)
	var all strings.Builder
	for _, file := range names {
		raw, err := fs.ReadFile(migrations.FS, file)
		if err != nil {
			t.Fatal(err)
		}
		up, _, _ := strings.Cut(string(raw), "-- +goose Down")
		all.WriteString(comment.ReplaceAllString(up, ""))
	}
	return all.String()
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
