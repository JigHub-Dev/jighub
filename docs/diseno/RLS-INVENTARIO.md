# Inventario de aislamiento por organización (RLS)

Qué tablas de jighub llevan datos de una organización, cómo se aíslan y cuáles no, y qué rutas cruzan organizaciones a propósito.
La fuente es `rls.Scoped` y `rls.Global` (`internal/rls/inventory.go`); la prueba `TestInventarioCompleto` y la comprobación de
arranque del modo cloud (`db.VerifyCloud`) exigen que toda tabla de la base esté en una de las dos y que las de organización
tengan `org_id`, RLS activada y forzada y una política. `TestInventarioDocumentado` compara los recuentos y las filas de este documento con esas dos listas. El mecanismo está en
`internal/rls`.

## Tablas de organización (338)

Las anteriores a las que llevan `20261231000100` entraron con la migración `20261231000000`; esas 20 con `20261231000100_rls_tablas_posteriores.sql`: eran de áreas que
landaron después de escribir la primera. Las tablas nuevas de ahora en adelante traen su propia llamada a `jighub_rls_aplicar`. Todas con `ENABLE` y `FORCE ROW LEVEL SECURITY` y la política `aislada_por_org` (`jighub_rls_ok(org_id)`; `audit_events` tiene
`lectura_por_org` y `alta_por_org`). «Copiada de» quiere decir que los triggers `a_org_id` (BEFORE INSERT) y `a_org_id_al_cambiar` (BEFORE UPDATE de la columna padre
o de `org_id`) ponen el `org_id` de la fila padre: **ninguna consulta de las áreas se reescribió**; si la fila padre no existe o no se ve desde ese contexto, el INSERT o el UPDATE falla con
`foreign_key_violation`. Modos: *estricta* (`org_id NOT NULL`, solo se ve en su organización), *org nulo solo para mantenimiento*
(`org_id` puede ser nulo, esas filas solo las ve el mantenimiento) y *org nulo visible para todos* (eventos y avisos sin proyecto,
colecciones de la instalación).

| Tabla | `org_id` | Modo | Desde |
|---|---|---|---|
| `org_members` | propia | estricta | 20261221160000 |
| `org_blocks` | propia (la escribe quien inserta) | estricta | 20261231100000 |
| `org_interaction_limits` | propia (la escribe quien inserta) | estricta | 20261232800000 |
| `org_first_contribution_holds` | propia (la escribe quien inserta) | estricta | 20261233900100 |
| `org_open_caps` | propia (la escribe quien inserta) | estricta | 20261234340000 |
| `projects` | propia | estricta | 20261221160000 |
| `teams` | propia | estricta | 20261221160000 |
| `team_members` | propia | estricta | 20261221160000 |
| `team_join_requests` | propia | estricta | 20261231730900 |
| `project_roles` | propia | estricta | 20261221160000 |
| `org_invitations` | propia | estricta | 20261221160000 |
| `org_member_invites` | propia (la escribe quien inserta) | estricta | 20261231377000 |
| `audit_events` | propia, nula permitida al escribir | lectura por organización; alta con o sin organización | 20261221160000 y esta pieza |
| `org_subscriptions` | propia | estricta | 20261221190400 |
| `org_quota_overrides` | propia | estricta | 20261221190400 |
| `invoices` | propia | estricta | 20261221190400 |
| `org_networks` | propia (la escribe quien inserta) | estricta | 20261231670000 |
| `org_autolinks` | propia (la escribe quien inserta) | estricta | 20261231669100 |
| `org_rules` | propia (la escribe quien inserta) | estricta | 20261231668000 |
| `org_member_privileges` | propia (la escribe quien inserta) | estricta | 20261234060000 |
| `org_designs` | propia (la escribe quien inserta) | estricta | 20261231760737 |
| `org_links` | propia (la escribe quien inserta) | estricta | 20261231904000 |
| `org_contacts` | propia (la escribe quien inserta) | estricta | 20261234000100 |
| `org_images` | propia (la escribe quien inserta) | estricta | 20261233020500 |
| `org_usage_months` | propia | estricta | 20261233707000 |
| `org_usage_days` | propia (la escribe la medición, en mantenimiento) | estricta | 20261234000370 |
| `org_duties` | propia (la escribe quien inserta) | estricta | 20261233030101 |
| `sso_group_rules` | propia (la escribe quien inserta) | estricta | 20261233030150 |
| `org_announcements` | propia (la escribe quien inserta) | estricta | 20261233010000 |
| `org_member_readmes` | propia (la escribe quien inserta) | estricta | 20261231904100 |
| `org_design_images` | propia (la escribe quien inserta) | estricta | 20261231760737 |
| `org_access_requests` | propia (la escribe quien inserta) | estricta | 20261241550000 |
| `org_access_reviews` | propia (la escribe quien inserta) | estricta | 20261232710100 |
| `org_custom_roles` | propia (la escribe quien inserta) | estricta | 20261232400000 |
| `org_former_members` | propia (la escribe quien inserta) | estricta | 20261241400000 |
| `org_deletion_grace` | propia (la escribe quien inserta) | estricta | `20261233001700` |
| `org_properties` | propia (la escribe quien inserta) | estricta | 20261231658000 |
| `project_property_values` | copiada de `projects` por `project_id` | estricta | 20261231658000 |
| `project_rules` | copiada de `projects` por `project_id` | estricta | 20261231668000 |
| `org_new_project_settings` | propia (la escribe quien inserta) | estricta | 20261231652000 |
| `org_discussions` | propia (la escribe quien inserta) | estricta | 20261231780700 |
| `project_own_labels` | copiada de `projects` por `project_id` | estricta | 20261231652000 |
| `release_note_settings` | copiada de `projects` por `project_id` | estricta | 20261231637000 |
| `label_merges` | copiada de `projects` por `project_id` | estricta | 20261231476100 |
| `project_announcements` | copiada de `projects` por `project_id` | estricta | 20261236940410 |
| `project_autolinks` | copiada de `projects` por `project_id` | estricta | 20261231654000 |
| `project_badge` | copiada de `projects` por `project_id` | estricta | 20261231601800 |
| `project_badge_key` | copiada de `projects` por `project_id` | estricta | 20261231601800 |
| `appeals` | copiada de `projects` por `project_id` | estricta | esta pieza |
| `automation_rules` | copiada de `projects` por `project_id` | estricta | 20261231477000 |
| `automation_runs` | copiada de `projects` por `project_id` | estricta | 20261231477000 |
| `blame_cache` | copiada de `projects` por `project_id` | estricta | esta pieza |
| `move_diff_cache` | copiada de `projects` por `project_id` | estricta | 20261241930000 |
| `move_diff_size` | copiada de `projects` por `project_id` | estricta | 20261241960000 |
| `deleted_backups` | ninguna: solo la toca el modo mantenimiento | estricta | 20261231341000 |
| `change_check_history` | copiada de `change_checks` por `check_id` | estricta | esta pieza |
| `change_checks` | copiada de `projects` por `project_id` | estricta | esta pieza |
| `deployment_events` | copiada de `projects` por `project_id` | estricta | `20261231461000` |
| `deployments` | copiada de `projects` por `project_id` | estricta | `20261231461000` |
| `environment_deployers` | copiada de `projects` por `project_id` | estricta | `20261231461000` |
| `environments` | copiada de `projects` por `project_id` | estricta | `20261231461000` |
| `code_file` | copiada de `projects` por `project_id` | estricta | esta pieza |
| `code_index_state` | copiada de `projects` por `project_id` | estricta | esta pieza |
| `collection_items` | copiada de `projects` por `project_id` | estricta | esta pieza |
| `collections` | propia (la escribe quien inserta) | org nulo visible para todos | esta pieza |
| `conv_comments` | copiada de `projects` por `project_id` | estricta | esta pieza |
| `conv_events` | copiada de `projects` por `project_id` | estricta | esta pieza |
| `conv_links` | copiada de `projects` por `project_id` | estricta | esta pieza |
| `conv_moderation` | copiada de `projects` por `project_id` | estricta | esta pieza |
| `conversation_pins` | copiada de `projects` por `project_id` | estricta | 20261231932000 |
| `conversation_summaries` | copiada de `projects` por `project_id` | estricta | 20261231930100 |
| `conversation_summary_requests` | copiada de `projects` por `project_id` | estricta | 20261231930100 |
| `conversation_visits` | copiada de `projects` por `project_id` | estricta | 20261231931000 |
| `purge_requests` | copiada de `projects` por `project_id` | estricta | D111 |
| `quarantine_stash` | copiada de `projects` por `project_id`; nula en lo de una cuenta | anulable | `20261231897000` |
| `conv_notices` | copiada de `projects` por `project_id` | estricta | esta pieza |
| `conv_reactions` | copiada de `conv_comments` por `comment_id` | estricta | esta pieza |
| `conv_refs` | copiada de `projects` por `project_id`; la organización citada (`target_org_id`) además la lee | estricta al escribir | esta pieza y `20261231887000` |
| `conv_revisions` | copiada de `conv_comments` por `comment_id` | estricta | esta pieza |
| `analysis_alerted` | copiada de `projects` por `project_id` | estricta | 20261231649400 |
| `analysis_coverage` | copiada de `projects` por `project_id` | estricta | 20261231643000 |
| `analysis_dismissal` | copiada de `projects` por `project_id` | estricta | 20261231643000 |
| `analysis_dismissal_cause` | copiada de `projects` por `project_id` | estricta | 20261231601801 |
| `analysis_finding` | copiada de `projects` por `project_id` | estricta | 20261231643000 |
| `analysis_follow` | copiada de `projects` por `project_id` | estricta | 20261231601701 |
| `analysis_report` | copiada de `projects` por `project_id` | estricta | 20261231643000 |
| `analysis_settings` | copiada de `projects` por `project_id` | estricta | 20261231649400 |
| `analysis_threshold` | copiada de `projects` por `project_id` | estricta | 20261231601700 |
| `deps_alert` | copiada de `projects` por `project_id` | estricta | 20261231641000 |
| `deps_file` | copiada de `projects` por `project_id` | estricta | 20261231641000 |
| `deps_package` | copiada de `projects` por `project_id` | estricta | 20261231641000 |
| `deps_state` | copiada de `projects` por `project_id` | estricta | 20261231641000 |
| `discussion_categories` | copiada de `projects` por `project_id` | estricta | esta pieza |
| `discussion_follows` | copiada de `projects` por `project_id` | estricta | 20261236791300 |
| `discussions` | copiada de `projects` por `project_id` | estricta | esta pieza |
| `discussion_imports` | copiada de `projects` por `project_id` | estricta | 20261231662000 |
| `discussion_import_comments` | copiada de `projects` por `project_id` | estricta | 20261231662000 |
| `discussion_stale_settings` | copiada de `projects` por `project_id` | estricta | 20261236620001 |
| `events` | copiada de `projects` por `project_id` | org nulo visible para todos | esta pieza |
| `file_views` | copiada de `projects` por `project_id` | estricta | esta pieza |
| `incident_owners` | copiada de `projects` por `project_id` | estricta | esta pieza |
| `interaction_limits` | copiada de `projects` por `project_id` | estricta | esta pieza |
| `issue_assignees` | copiada de `issues` por `issue_id` | estricta | esta pieza |
| `issue_blocks` | copiada de `issues` por `blocker_id` | estricta | esta pieza |
| `issue_claims` | copiada de `projects` por `project_id` | estricta | 20261233500000 |
| `issue_cross_links` | copiada de `issues` por `from_id` | estricta | 20261233000000 |
| `issue_exports` | copiada de `projects` por `project_id` | estricta | `20261231471000` |
| `project_deletions` | copiada de `projects` por `project_id` | estricta | `20261232731000` |
| `project_access_requests` | copiada de `projects` por `project_id` | estricta | `20261234050000` |
| `project_exports` | copiada de `projects` por `project_id` | estricta | `20261231656000` |
| `issue_file_imports` | copiada de `projects` por `project_id` | estricta | `20261231471100` |
| `issue_images` | copiada de `projects` por `project_id` | estricta | `20261231474000` |
| `issue_import_comments` | copiada de `projects` por `project_id` | estricta | esta pieza |
| `issue_import_people` | copiada de `projects` por `project_id` | estricta | `20261231471100` |
| `issue_imports` | copiada de `projects` por `project_id` | estricta | esta pieza |
| `issue_land_links` | copiada de `projects` por `project_id` | estricta | esta pieza |
| `issue_parents` | copiada de `issues` por `child_id` | estricta | esta pieza |
| `issue_scan_state` | copiada de `projects` por `project_id` | estricta | esta pieza |
| `issue_search` | copiada de `projects` por `project_id` | estricta | 20261251000140 |
| `issue_transfers` | copiada de `projects` por `from_project_id` | estricta | esta pieza |
| `discussion_transfers` | copiada de `projects` por `from_project_id` | estricta | 20261234000910 |
| `issue_types` | propia | estricta | 20261231478100 |
| `issue_types_seeded` | propia | estricta | 20261231478100 |
| `issues` | copiada de `projects` por `project_id` | estricta | esta pieza |
| `issue_filters` | copiada de `projects` por `project_id` | estricta | 20261231476000 |
| `issue_filter_alerts` | copiada de `projects` por `project_id` | estricta | 20261231476000 |
| `issue_parent_history` | copiada de `issues` por `child_id` | estricta | 20261233000100 |
| `label_applications` | copiada de `projects` por `project_id` | estricta | esta pieza |
| `labels` | propia (la escribe quien inserta) | estricta | esta pieza |
| `labels_seeded` | propia (la escribe quien inserta) | estricta | esta pieza |
| `shared_replies` | propia (la escribe quien inserta) | estricta | 20261231930000 |
| `land_reviews` | copiada de `projects` por `project_id` | estricta | esta pieza |
| `leaked_secrets` | copiada de `projects` por `project_id` | estricta | 20261231458000 |
| `milestones` | copiada de `projects` por `project_id` | estricta | esta pieza |
| `notifications` | copiada de `projects` por `project_id` | org nulo visible para todos | esta pieza |
| `path_current` | copiada de `projects` por `project_id` | estricta | 20261231454000 |
| `path_touch` | copiada de `projects` por `project_id` | estricta | esta pieza |
| `profile_pins` | copiada de `projects` por `project_id` | estricta | esta pieza |
| `project_blocks` | copiada de `projects` por `project_id` | estricta | esta pieza |
| `project_conduct` | copiada de `projects` por `project_id` | estricta | esta pieza |
| `project_covers` | copiada de `projects` por `project_id` | estricta | portada subida (galería del inicio) |
| `project_card_data` | copiada de `projects` por `project_id` | estricta | prefiere la tarjeta de datos a la portada del README al compartir |
| `project_facets` | copiada de `projects` por `project_id` | estricta | Explorar con filtros |
| `project_gallery` | copiada de `projects` por `project_id` | estricta | galería del inicio |
| `project_import_authors` | copiada de `project_imports` por `import_id` | estricta | esta pieza |
| `project_import_writes` | propia (la escribe quien inserta, con la organización de la importación) | estricta | 20261231430000 |
| `project_imports` | propia (la escribe quien inserta) | estricta | esta pieza |
| `project_interaction` | copiada de `projects` por `project_id` | estricta | esta pieza |
| `project_now` | copiada de `projects` por `project_id` | estricta | 20261238900000 |
| `project_numbers` | copiada de `projects` por `project_id` | estricta | esta pieza |
| `project_subscriptions` | copiada de `projects` por `project_id` | estricta | esta pieza |
| `proposal_changes` | copiada de `proposal_revisions` por `revision_id` | estricta | esta pieza |
| `proposal_auto_merges` | copiada de `proposals` por `proposal_id` | estricta | 20261231631000 |
| `proposal_backports` | copiada de `proposals` por `proposal_id` | estricta | 20261236784300 |
| `proposal_undos` | copiada de `proposals` por `proposal_id` | estricta | 20261236940000 |
| `proposal_held_merges` | copiada de `proposals` por `proposal_id` | estricta | 20261232410700 |
| `proposal_checks` | copiada de `proposals` por `proposal_id` | estricta | esta pieza |
| `proposal_revisions` | copiada de `proposals` por `proposal_id` | estricta | esta pieza |
| `proposal_settings` | copiada de `projects` por `project_id` | estricta | esta pieza |
| `proposals` | copiada de `projects` por `project_id` | estricta | esta pieza |
| `recurring_issues` | copiada de `projects` por `project_id` | estricta | 20261231478150 |
| `release_assets` | copiada de `releases` por `release_id` | estricta | esta pieza |
| `release_attachments` | copiada de `releases` por `release_id` | estricta | esta pieza |
| `release_downloads` | copiada de `releases` por `release_id` | estricta | esta pieza |
| `release_fixes_pending` | copiada de `projects` por `project_id` | estricta | 20261251000022 |
| `release_notices_pending` | copiada de `projects` por `project_id` | estricta | 20261251000021 |
| `request_file_versions` | copiada de `projects` por `project_id` | estricta | 20261251000072 |
| `request_files` | copiada de `projects` por `project_id` | estricta | 20261251000072 |
| `request_proofs` | copiada de `projects` por `project_id` | estricta | 20261251000110 |
| `request_undo_steps` | copiada de `projects` por `project_id` | estricta | 20261251000061 |
| `request_undos` | copiada de `projects` por `project_id` | estricta | 20261251000061 |
| `release_watches` | copiada de `projects` por `project_id` | estricta | 20261231674000 |
| `releases` | copiada de `projects` por `project_id` | estricta | esta pieza |
| `runner_projects` | propia (la escribe quien inserta) | estricta | 20261231270000 |
| `runners` | propia (la escribe quien inserta) | estricta | 20261231270000 |
| `replace_batch_items` | copiada de `projects` por `project_id` | estricta | 20261238800000 |
| `reports` | copiada de `projects` por `project_id` | org nulo solo para mantenimiento | esta pieza |
| `review_requests` | copiada de `projects` por `project_id` | estricta | esta pieza |
| `sanctions` | copiada de `projects` por `project_id` | estricta | esta pieza |
| `stars` | copiada de `projects` por `project_id` | estricta | esta pieza |
| `symbol_def` | copiada de `projects` por `project_id` | estricta | esta pieza |
| `symbol_file` | copiada de `projects` por `project_id` | estricta | esta pieza |
| `task_accepts` | copiada de `projects` por `project_id` | estricta | 20261231444000 |
| `task_marks` | copiada de `projects` por `project_id` | estricta | 20261231443000 |
| `task_run_files` | copiada de `task_runs` por `run_id` | estricta | 20261231443000 |
| `task_run_log` | copiada de `task_runs` por `run_id` | estricta | 20261231443000 |
| `task_runs` | copiada de `projects` por `project_id` | estricta | 20261231443000 |
| `task_secret_runners` | copiada de `projects` por `project_id` | estricta | 20261231444000 |
| `task_secrets` | copiada de `projects` por `project_id` | estricta | 20261231444000 |
| `land_clashes` | copiada de `projects` por `project_id` | estricta | 20261231620000 |
| `land_diary_cursor` | copiada de `projects` por `project_id` | estricta | 20261234871300 |
| `issue_plan_pauses` | copiada de `projects` por `project_id` | estricta | 20261237000000 |
| `issue_queue_hints` | copiada de `projects` por `project_id` | estricta | 20261237500000 |
| `issue_queue` | copiada de `projects` por `project_id` | estricta | 20261231620100 |
| `issue_queue_askers` | copiada de `projects` por `project_id` | estricta | 20261234610000 |
| `issue_queue_attempts` | copiada de `projects` por `project_id` | estricta | 20261231628100 |
| `issue_queue_closed` | copiada de `projects` por `project_id` | estricta | 20261235781400 |
| `issue_queue_done` | copiada de `projects` por `project_id` | estricta | 20261234000101 |
| `issue_queue_drain` | copiada de `projects` por `project_id` | estricta | 20261240710000 |
| `stall_alert_settings` | copiada de `projects` por `project_id` | estricta | 20261234200700 |
| `stall_alerts` | copiada de `projects` por `project_id` | estricta | 20261234200700 |
| `stall_watch` | copiada de `projects` por `project_id` | estricta | 20261234200700 |
| `swarm_notes` | copiada de `projects` por `project_id` | estricta | 20261234310000 |
| `agent_errands` | copiada de `projects` por `project_id` | estricta | 20261236620000 |
| `agent_progress` | copiada de `projects` por `project_id` | estricta | 20261236930000 |
| `agent_questions` | copiada de `projects` por `project_id` | estricta | 20261231620200 |
| `agent_question_settings` | copiada de `projects` por `project_id` | estricta | 20261231629100 |
| `traffic_days` | copiada de `projects` por `project_id` | estricta | 20261231750500 |
| `traffic_items` | copiada de `projects` por `project_id` | estricta | 20261231750500 |
| `trash_entries` | propia | estricta | 20261234100000 |
| `trunk_counts` | copiada de `projects` por `project_id` | estricta | 20261231456000 |
| `trunk_index` | copiada de `projects` por `project_id` | estricta | esta pieza |
| `trunk_index_state` | copiada de `projects` por `project_id` | estricta | esta pieza |
| `trunk_settings` | copiada de `projects` por `project_id` | estricta | esta pieza |
| `trunk_owners` | copiada de `projects` por `project_id` | estricta | esta pieza |
| `verify_runs` | copiada de `projects` por `project_id` | estricta | esta pieza |
| `webhook_deliveries` | copiada de `webhooks` por `webhook_id` | estricta | esta pieza |
| `webhooks` | propia (la escribe quien inserta) | estricta | esta pieza |
| `audit_streams` | propia (la escribe quien inserta) | org nulo solo para mantenimiento | 20261231666000 |
| `audit_stream_queue` | la del destino, la pone el disparador de `audit_events` | org nulo solo para mantenimiento | 20261231666000 |
| `conv_subscriptions` | copiada de `projects` por `project_id` | estricta | 20261231000100 |
| `discussion_poll_options` | copiada de `discussions` por `discussion_id` | estricta | 20261231000100 |
| `discussion_poll_picks` | copiada de `discussions` por `discussion_id` | estricta | 20261239320000 |
| `discussion_poll_votes` | copiada de `discussions` por `discussion_id` | estricta | 20261231000100 |
| `discussion_votes` | copiada de `discussions` por `discussion_id` | estricta | 20261231000100 |
| `incident_notes` | copiada de `projects` por `project_id` | estricta | 20261231000100 |
| `migration_notes` | copiada de `migrations` por `migration_id` | estricta | 20261231000100 |
| `migration_steps` | copiada de `migrations` por `migration_id` | estricta | 20261231000100 |
| `migrations` | propia (la escribe quien inserta) | estricta | 20261231000100 |
| `org_domains` | propia (la escribe quien inserta; sin política hasta esta migración) | estricta | 20261231000100 |
| `project_mirror_runs` | copiada de `project_mirrors` por `mirror_id` | estricta | 20261231000100 |
| `project_mirrors` | propia (la escribe quien inserta) | estricta | 20261231000100 |
| `project_push_mirrors` | propia (la escribe quien inserta) | estricta | 20261231644000 |
| `proposal_trunks` | copiada de `proposals` por `proposal_id` | estricta | 20261231000100 |
| `pull_import_comments` | copiada de `projects` por `project_id` | estricta | 20261231000100 |
| `pull_imports` | copiada de `projects` por `project_id` | estricta | 20261231000100 |
| `source_commits` | copiada de `projects` por `project_id` | estricta | 20261231220000 |
| `change_authorship` | copiada de `projects` por `project_id` | estricta | 20261231240000 |
| `imported_authors` | copiada de `projects` por `project_id` | estricta | 20261231240000 |
| `jig_name_links` | propia (la escribe quien inserta) | estricta | 20261231240000 |
| `upstream_pulls` | copiada de `projects` por `project_id` | estricta | 20261231440000 |
| `project_sites` | copiada de `projects` por `project_id` | estricta | 20261231432000 |
| `scim_bajas` | propia (se escribe al dar de baja por SCIM) | estricta | 20261231358500 |
| `secret_scan_state` | copiada de `projects` por `project_id` | estricta | 20261231458000 |
| `secret_settings` | copiada de `projects` por `project_id` | estricta | 20261231458000 |
| `scim_group_rest` | propia (la escribe quien inserta) | estricta | 20261241310000 |
| `scim_resources` | propia (política desde su migración) | estricta | 20261231000100 |
| `scim_team_pending` | propia (la escribe quien inserta) | estricta | 20261231410000 |
| `scim_tokens` | propia (política desde su migración) | estricta | 20261231000100 |
| `sponsor_profiles` | propia (nula en el perfil de una persona) | org nulo visible para todos | 20261231000100 |
| `sponsor_tiers` | copiada de `sponsor_profiles` por `profile_id` | org nulo visible para todos | 20261231000100 |
| `sponsorships` | copiada de `sponsor_profiles` por `profile_id` | org nulo visible para todos | 20261231000100 |
| `project_lists` | propia (la escribe quien inserta; nula en las listas de una persona) | org nulo visible para todos | 20261231140000 |
| `sso_connections` | propia (política desde su migración) | estricta | 20261231000100 |
| `sso_token_authorizations` | propia (`org_id`, de la conexión con que se autoriza) | estricta | 20261231730100 |
| `api_token_org_cuts` | propia (la organización que quita el acceso; la escribe quien inserta) | estricta | 20261231731300 |
| `org_token_policy_since` | propia (la escribe un disparador de `organizations`) | estricta | 20261231731300 |
| `sso_saml_assertions` | propia (`org_id`, la escribe quien inserta; la conexión sale de la dirección) | estricta | 20261231140500 |
| `oauth_org_settings` | propia (la escribe quien inserta) | estricta | 20261231150001 |
| `oauth_org_apps` | propia (la escribe quien inserta) | estricta | 20261231150001 |
| `oauth_org_requests` | propia (la escribe quien inserta) | estricta | 20261231160200 |
| `oauth_grant_org_approvals` | propia (la escribe quien inserta) | estricta | 20261233100500 |
| `app_installations` | propia (la escribe quien inserta) | compartida | 20261231690000 |
| `account_imports` | propia (la escribe quien inserta) | estricta | 20261231651000 |
| `account_import_repos` | copiada de `account_imports` | estricta | 20261231651000 |
| `trust_policies` | propia (la escribe quien inserta) | estricta | 20261231130001 |
| `trust_policy_org_approvals` | propia (la escribe quien inserta) | estricta | 20261233100500 |
| `trust_token_uses` | propia (la escribe quien inserta) | estricta | 20261231130001 |
| `project_reservations` | propia (la escribe quien inserta, con el contexto de la organización destino) | estricta | 20261231170000 |
| `project_redirects` | propia: la organización que tenía antes el proyecto traspasado | estricta | 20261231730000 |
| `project_transfer_requests` | propia: la organización que tiene el proyecto; quien recibe la lee en mantenimiento | estricta | 20261231730600 |
| `project_storage` | copiada de `projects` por `project_id` | estricta | 20261231283000 |
| `storage_holds` | propia (la escribe quien inserta; lo lee internal/espacio en mantenimiento) | estricta | 20261231283000 |
| `wiki_aliases` | copiada de `projects` por `project_id` | estricta | 20261231630000 |
| `wiki_images` | copiada de `projects` por `project_id` | estricta | 20261231630000 |
| `wiki_pages` | copiada de `projects` por `project_id` | estricta | 20261231630000 |
| `wiki_revisions` | copiada de `projects` por `project_id` | estricta | 20261231630000 |
| `wiki_settings` | copiada de `projects` por `project_id` | estricta | 20261231630000 |
| `wiki_suggestions` | copiada de `projects` por `project_id` | estricta | 20261237311000 |
| `project_templates` | copiada de `projects` por `project_id` | estricta | 20261231650000 |
| `saved_later` | copiada de `projects` por `project_id` | estricta | 20261239520000 |
| `security_reports` | copiada de `projects` por `project_id` | estricta | 20261231673000 |
| `security_report_messages` | copiada de `projects` por `project_id` | estricta | 20261231673000 |
| `project_deploy_keys` | propia | estricta | 20261231230000 |
| `change_marks` | copiada de `projects` por `project_id` | estricta | 20261231390200 |
| `change_seen` | copiada de `projects` por `project_id` | estricta | 20261251000003 |
| `land_check_skips` | copiada de `projects` por `project_id` | estricta | 20261231442000 |
| `proposal_auto_labels` | copiada de `projects` por `project_id` | estricta | 20261232830100 |
| `proposal_file_views` | copiada de `projects` por `project_id` | estricta | 20261232820100 |
| `proposal_review_requests` | copiada de `projects` por `project_id` | estricta | 20261231740500 |
| `freeze_windows` | copiada de `projects` por `project_id` | estricta | 20261231610000 |
| `freeze_passes` | copiada de `projects` por `project_id` | estricta | 20261231610000 |
| `first_contribution_holds` | copiada de `projects` por `project_id` | estricta | 20261233100000 |
| `held_contributions` | copiada de `projects` por `project_id` | estricta | 20261233100000 |
| `api_usage` | propia (la escribe quien inserta): la que responde por el agente o la dueña de la aplicación | compartida | 20261231649300 |
| `proposal_verdicts` | copiada de `projects` por `project_id` | estricta | 20261231633000 |
| `project_figures` | copiada de `projects` por `project_id` | estricta | 20261231515000 |
| `project_estimates` | copiada de `projects` por `project_id` | estricta | 20261231941000 |
| `packages` | copiada de `projects` por `project_id` | estricta | 20261231700000 |
| `package_versions` | copiada de `packages` por `package_id` | estricta | 20261231700000 |
| `package_files` | copiada de `package_versions` por `version_id` | estricta | 20261231700000 |
| `package_tags` | copiada de `packages` por `package_id` | estricta | 20261231700000 |
| `package_numbers` | propia | estricta | 20261231700000 |
| `package_blobs` | copiada de `projects` por `project_id` | estricta | 20261251000060 |
| `package_pending_blobs` | propia | estricta | 20261251000060 |
| `package_manifest_uses` | copiada de `projects` por `project_id` | estricta | 20261251000060 |
| `package_fixed_tags` | propia | estricta | 20261251000060 |
| `path_watches` | copiada de `projects` por `project_id` | estricta | 20261231600800 |
| `path_intents` | copiada de `projects` por `project_id` | estricta | 20261234330000 |
| `code_search_state` | copiada de `projects` por `project_id` | estricta | 20261231601000 |
| `code_search_counts` | copiada de `projects` por `project_id` | estricta | 20261239530000 |
| `trunk_notes` | copiada de `projects` por `project_id` | estricta | 20261231600801 |
| `agent_token_usage` | copiada de `projects` por `project_id` | estricta | 20261231625000 |
| `project_upload_excluded` | copiada de `projects` por `project_id` | estricta | 20261251000330 |
| `project_usage_badge` | copiada de `projects` por `project_id` | estricta | 20261231625100 |
| `token_budgets` | copiada de `projects` por `project_id` | estricta | 20261231627500 |
| `analysis_proposal_report` | copiada de `projects` por `project_id` | estricta | 20261231940000 |
| `issue_queue_settings` | copiada de `projects` por `project_id` | estricta | 20261231628300 |
| `queue_breakers` | copiada de `projects` por `project_id` | estricta | 20261240310000 |
| `queue_breaker_stops` | copiada de `projects` por `project_id` | estricta | 20261240310000 |
| `oauth_grant_org_cuts` | propia | estricta | 20261231898003 |
| `org_invitation_uses` | propia | estricta | 20261231895000 |
| `proposal_assignees` | copiada de `projects` por `project_id` | estricta | 20261231903000 |
| `trust_policy_org_cuts` | propia | estricta | 20261231900500 |
| `org_agent_ceiling` | propia (la escribe quien inserta) | estricta | 20261233030100 |
| `org_token_approval_policy` | propia (la escribe quien inserta) | estricta | 20261233020101 |
| `org_token_approvals` | propia (la escribe quien inserta) | estricta | 20261233020101 |
| `task_retention` | copiada de `projects` por `project_id` | estricta | 20261231629720 |
| `project_halts` | copiada de `projects` por `project_id` | estricta | 20261231629800 |
| `project_help_wanted` | copiada de `projects` por `project_id` | estricta | 20261236952700 |
| `help_offers` | copiada de `projects` por `project_id` | estricta | 20261236952700 |
| `incident_issues` | copiada de `projects` por `project_id` | estricta | 20261237840000 |
| `incident_queue_auto` | copiada de `projects` por `project_id` | estricta | 20261237840000 |
| `issue_queue_caps` | copiada de `projects` por `project_id` | estricta | 20261237431000 |
| `code_watches` | copiada de `projects` por `project_id` | estricta | 20261237700000 |
| `help_credits` | copiada de `projects` por `project_id` | estricta | 20261237724300 |
| `test_report` | copiada de `projects` por `project_id` | estricta | 20261238000000 |
| `test_case` | copiada de `projects` por `project_id` | estricta | 20261238000000 |

## Tablas globales (100)

Sin `org_id` ni política. Cada una es de la instalación, de una persona, o de varias organizaciones a la vez; ninguna se lee por
organización. `TestInventarioCompleto` falla si una de estas gana una columna `org_id` (señal de que debería estar arriba).

| Tabla | Por qué es global |
|---|---|
| `organizations` | El directorio de la instalación. Resolver el slug de una dirección a su organización es lo primero que hace cada petición, antes de tener contexto. Solo guarda nombre y slug. |
| `plans` | Catálogo de planes de la instalación. |
| `users` | Las cuentas son de la instalación; una persona está en varias organizaciones. Lo que dice de qué organización es cada agente (`responsible_org_id`) no es secreto entre organizaciones: aparece en listas de miembros. |
| `account_emails`, `email_codes`, `auth_throttle`, `webauthn_credentials`, `auth_ceremonies`, `sessions`, `identities`, `user_totp`, `recovery_codes`, `second_factor_challenges`, `known_devices`, `login_alerts` | Identidad y acceso de una persona, antes de saber a qué organización va. |
| `token_sightings` | Secretos de jighub vistos escritos (`internal/tokens/hallados.go`): solo su huella y dónde. Lo llena un disparador desde cualquier organización y lo lee la pasada de fondo y quien responde por la credencial, en mantenimiento; a quien no puede leer el proyecto no se le nombra. |
| `api_idempotency_keys` | Las `Idempotency-Key` de la API (`internal/idempotencia`): como `dpop_proofs`, de la instalación. Un envío puede no ser de ninguna organización (crear una) y a una fila solo se llega por su `id`, un SHA-256 con el token o la cuenta, la ruta y la clave. La respuesta guardada va cifrada con la clave maestra. |
| `api_tokens` | De una persona (o agente); `project_ids` los limita. Un token nunca puede más que su titular (authz). |
| `app_listings`, `app_screenshots`, `app_withdrawals` | Directorio de aplicaciones: la ficha, sus capturas y la retirada son de una aplicación, como `oauth_apps`, y la administración de la instalación. `app_installations` sí lleva RLS: las de una persona (sin `org_id`) se ven en cualquier contexto y se filtran por `user_id`. |
| `oauth_apps`, `oauth_grants`, `oauth_codes`, `oauth_tokens` | Servidor OAuth 2.1 (`internal/oauthsrv`). Una aplicación es de una persona o de una organización (`owner_org_id`, no `org_id`: la ven, al consentir, personas de cualquier organización, y una organización aprueba aplicaciones ajenas). Autorización, códigos y tokens son de una persona, como `api_tokens`. Solo guardan SHA-256. Los endpoints `/oauth/*` y Ajustes corren en mantenimiento; lo que impide que una aplicación toque una organización que no la aprobó es `TokenScope.DenyOrgs` en `authz`, no la RLS. |
| `org_origins` | Quién creó cada organización y cuál es el espacio personal de cada quien. Es de una persona (la columna es `organization_id`, no `org_id`): solo sirve para contar su límite de organizaciones gratis. |
| `takedowns` | Lo oculto o retirado de una cuenta, con su motivo, su apelación y en qué quedó: es de una persona (la lee desde su bandeja, con proyectos de varias organizaciones) o de una organización, y la resuelve quien modera o quien administra la instalación. |
| `terms_acceptances`, `account_suspensions` | De una persona: qué versión de las condiciones aceptó, y si la instalación la tiene suspendida (lo escondido va en `hidden`, con proyectos de varias organizaciones). |
| `storage_alerts` | El último escalón de espacio avisado a un dueño, que es una persona (con varias organizaciones) o una organización: solo un identificador y un porcentaje. La escribe la vuelta periódica, en mantenimiento. |
| `storage_grants` | El tope de espacio que la administración puso a una persona. |
| `agent_grants` | El tope de agentes que la administración puso a una persona. |
| `agent_hours` | El horario de un agente (`internal/horario`): es de la cuenta, como sus `api_tokens`, y el agente de una persona no tiene organización. |
| `agent_land_scope`, `agent_unindexed_lands` | Para contar los topes de un agente lo que el índice aún no tiene (`internal/topesagente`): de la cuenta del agente y en todos sus proyectos; solo nombre del agente, identificadores, números y fechas. |
| `agent_limits` | Topes que quien responde por un agente le pone (cambios por hora, archivos por cambio). De la cuenta del agente, como `api_tokens`; solo números, fechas e identificadores. |
| `agent_queue_rules` | Qué puede tomar un agente de las colas, fijado por quien responde por él (`internal/issues`): es de la cuenta, como `agent_hours`. |
| `agent_transfers` | Peticiones de pasar la responsabilidad de un agente de una persona a otra: son de las dos cuentas, sin organización. |
| `agent_trunks` | En qué troncos puede entrar un agente (`internal/tokens`): es de la cuenta, como `agent_hours`. |
| `agent_backings` | Quién dio a una cuenta una credencial y entre qué momentos. De una persona (o agente), como las credenciales que anota; solo identificadores. |
| `project_creations` | El cupo diario de proyectos de una persona, sume en la organización que sume. |
| `team_mention_sends` | Las menciones de equipo de una cuenta en la última hora, para su freno, en la organización que sea. Solo la cuenta y el momento. |
| `notice_sends` | A cuántas personas avisó una cuenta en 24 horas, para sus topes, en la organización que sea. Solo identificadores. |
| `text_writes` | Lo escrito en 24 horas por una cuenta, para sus topes, en la organización que sea. |
| `project_text` | Cuánto texto suma cada proyecto: solo cifras, lo lee y escribe quien aplica los topes. |
| `signing_keys` | Claves del emisor de tokens hacia jigd: de la instalación. |
| `installation_keys` | Claves derivadas de la maestra, cifradas (avisos del teléfono, huellas, bajas de correo): de la instalación. |
| `jig_pending_closes` | Proyectos de jig cerrados en jighub que jig aún no confirmó: jig tiene un solo interruptor por proyecto. |
| `jigd_cortes` | A quién hay que cortar en jigd lo ya firmado (`internal/cortejigd`): lo apunta la base desde tablas de cualquier organización y se marca al mandarlo y se borra pasados 10 minutos. |
| `jigd_emitidos` | Qué proyectos de jig alcanza cada token hacia jigd todavía vigente (`internal/cortejigd`): lo apunta quien firma, para cuentas de cualquier organización, y se borra al vencer. |
| `jig_visibility_turns` | Quién está escribiendo en jig la visibilidad de un proyecto, y hasta cuándo: un turno por proyecto de jig, sea de la organización que sea. |
| `device_codes`, `device_code_attempts` | Flujo de dispositivo: un código existe antes de saber de quién es, y los intentos se cuentan por cuenta o IP. Solo SHA-256. |
| `instance_settings` | Ajustes que la administración cambia en `/admin`: de la instalación. |
| `service_incidents`, `service_incident_updates` | Incidentes de la página pública de estado: los escribe la administración, de la instalación entera. |
| `instance_announcement` | El aviso que la administración pone arriba de todas las páginas: de la instalación, una fila como mucho. |
| `status_subscribers`, `status_subscription_requests`, `status_mail_queue` | Direcciones que siguen el estado del servicio por correo, las que esperan confirmar y lo que aún no les salió: gente sin cuenta, de la instalación entera. |
| `osv_affected`, `osv_sync` | Base pública de fallos conocidos de OSV y su última descarga: la misma para toda la instalación. |
| `purged_log` | Líneas ya aplicadas de la lista de lo eliminado para siempre: identificadores y fechas de toda la instalación. |
| `mail_retries` | Direcciones con fallos pasajeros de correo: una dirección no es de ninguna organización. |
| `mail_suppressed` | Direcciones que el servidor de correo rechaza para siempre: tampoco son de una organización. |
| `mail_days` | Cuántos correos salieron cada día: el cupo es de la instalación entera. |
| `moderation_actions` | Proyectos ocultos, perfiles vaciados y diseños, imágenes y descripciones de organización retirados por quien administra la instalación: es de la instalación. |
| `dpop_proofs` | Pruebas DPoP ya usadas (un SHA-256 y su vencimiento): de la instalación, se comprueban antes de saber a qué organización va el token. |
| `notification_prefs`, `muted_agents`, `follows`, `topic_follows`, `user_blocks` | Preferencias y relaciones entre cuentas, no de una organización. |
| `waiting_snoozes` | Lo que una persona dejó para después en lo que espera respuesta: es de su cuenta. |
| `event_marks` | Marcas del reparto de avisos: número de evento y marca, sin datos de ninguna organización. |
| `member_invites_sent` | El cupo diario de quien invita, sumando todas las organizaciones; solo quién y cuándo. |
| `email_confirmations`, `security_mails`, `former_security_addresses` | Confirmación de la dirección de avisos, correos de seguridad y direcciones que dejaron de regir: de la cuenta de una persona. |
| `push_devices` | Los dispositivos con avisos de una persona (atados a la sesión con la que reciben). Cada consulta de la web lleva su `user_id`; el reparto (`internal/push`) corre en mantenimiento y comprueba el permiso de lectura antes de enviar. |
| `code_searches` | Búsquedas de código que una persona guardó para que le avisen: son de su cuenta y miran proyectos de varias organizaciones (`internal/searchwatch`). |
| `saved_replies` | Textos que una persona reutiliza al comentar: son de su cuenta y los usa en proyectos de varias organizaciones. Solo los lee y escribe su dueña (`internal/replies`, `user_id` en cada consulta). |
| `reputation`, `reputation_marks` | La reputación es de la persona responsable, en toda la instalación. `reputation_marks.project_id` apunta a un proyecto pero la marca es de la persona. |
| `renamed_names` | Nombres de antes de organizaciones, cuentas y proyectos renombrados: la reserva vale en toda la instalación y se consulta antes de saber de qué organización es una dirección. No lleva `org_id`. |
| `user_issue_views` | Búsquedas de issues que una cuenta guardó en `/issues`: son suyas y miran proyectos de varias organizaciones. |
| `user_handles`, `email_authorship_optouts` | Quién tuvo cada nombre de usuario y «los cambios de este correo no son míos»: de la cuenta, como `users`. |
| `gallery_order`, `gallery_topics` | El orden y los temas de la galería pública, que mira a la vez lo de todas las organizaciones. Los escribe la base desde cualquiera (disparadores de `projects` y `project_gallery`). No deciden quién ve qué: la galería vuelve a mirar `projects` en cada petición. |
| `topic_info` | Descripción de un tema (etiqueta de proyectos) para toda la instalación. |
| `profile_designs`, `profile_design_images` | El diseño propio del perfil de una persona y sus imágenes: son de su cuenta, no de una organización. |
| `profile_links`, `profile_status`, `project_list_items` | La ficha de una persona (enlaces, estado) y los elementos de las listas: una lista de persona mezcla proyectos de varias organizaciones. Quien lee una lista pasa por `project_lists` (aislada si es de una organización) y por `projects`, que sí está aislada. |
| `avatars` | La foto de perfil es un dato de la cuenta. |
| `proposal_attempts` | Peticiones recientes de propuestas de cada cuenta, para sus topes (`internal/proposals/topes.go`). |
| `client_versions` | De una persona (o agente): la última versión de jh y de jig con que entró. La escribe el volcado, en mantenimiento, y solo la lee quien administra la instalación y la descarga de datos propia. |
| `closed_account_marks` | Marcas de cuentas borradas (hash del correo y cuenta): las sanciones son de cualquier organización y el correo se demuestra fuera de todas. |

Tablas de las bibliotecas (`goose_*`, `river_*`) no cuentan.

## Rutas que cruzan organizaciones (contexto de mantenimiento)

Una petición corre con la organización de su dirección (`/{org}/…`, `/orgs/{org}/…`, `/api/v1/orgs/{org}/…`,
`/api/v1/projects/{org}/…`) o, si no tiene una sola, con contexto de mantenimiento; lo que no está clasificado no ve nada. La lista
es `rlsMaint` en `internal/web/rls.go` y `crossOrg` en `internal/api/scope.go`; las pruebas fallan si una ruta reservada o de la API
no está clasificada. En mantenimiento la política deja pasar todo: quien lo usa sigue obligado a filtrar y a autorizar (`authz`).

La puerta de las ventanas de congelación (`internal/congelacion`) lee en mantenimiento porque pregunta por el nombre del
proyecto en jig o por cada proyecto al firmar un token, a veces sin organización de la petición: filtra por ese proyecto y no
devuelve a nadie más que la frase del rechazo.

La autoría de un derivado (`internal/autoria/origen.go`) lee en mantenimiento quién propuso, y con qué título, lo que copió de
su original: solo si el original es público, y solo para enseñarlo.

| Ruta | Por qué cruza |
|---|---|
| `/` , `/explorar`, `/buscar`, `/u/…`, `/sitemap*`, `/tarjeta.png`, `/temas.atom` | Directorio y perfiles públicos: lo público de todas las organizaciones, y los proyectos de una persona están en varias. |
| `/proyectos`, `/issues`, `/propuestas`, `/avisos`, `/importaciones` | Lo de la persona en todas sus organizaciones. |
| `/ajustes/…` | Cuenta personal: sesiones, tokens, passkeys, agentes propios. |
| `/dispositivo`, `/ajustes/maquinas/…` | Las máquinas y runners de la persona, en todas sus organizaciones; `authz` y la dueña del runner deciden. |
| `/orgs` (lista y alta) | Las organizaciones de la persona; `/orgs/{org}/…` sí fija la organización. |
| `/nuevo`, `/importar` | La organización de destino se elige en el formulario. |
| `/reportar` | Lo reportado puede ser de cualquier organización; `authz` decide si quien reporta lo ve. |
| `/moderacion`, `/admin/…` | Reportes de todos los proyectos que modera la persona; administración de la instalación (`/admin/auditoria` y los destinos de su envío incluidos). |
| `/bienvenida`, `/migrar/…`, `/migraciones/{id}/…`, `/traer/…` | Primeros pasos de la persona (lo que hizo en todas sus organizaciones); migrar desde otra plataforma elige la organización de destino en el formulario; una migración se abre por su identificador y es su fila la que dice la organización, así que el contexto no puede saberla antes de leerla. |
| `/entrar`, `/registro`, `/recuperar`, `/invitacion/…`, `/oauth/…` | Identidad: la organización se descubre dentro del flujo (invitación por su token, SSO, proyecto pedido al canjear un token). |
| `/sso/entrar` (formulario y POST) | Resuelve un correo a su organización por dominio verificado: busca en todas las organizaciones. |
| `GET /api/v1/user`, `/user/notifications`, `/orgs`, `/projects`, `/issues` | Lo que el token puede ver en todas las organizaciones. |
| Arranque, `Maintain` (`RenewDue`, `syncVisibility`, sincronización de proyectos), vigilante de jigd, `jighub admin` | No hay petición detrás: `cmd/jighub/main.go` los pone en mantenimiento. |
| Trabajos de la cola que cruzan organizaciones (correo, avisos de seguridad, barridos, refresco general, rescate sin latido) | Declarados uno a uno, con su porqué, en `internal/jobs/alcance.go`. El resto de trabajos corre con la organización de su dato. |
| Migraciones | `db.Migrate` corre en mantenimiento (el relleno de `org_id` lee todas las organizaciones). |
| `jigd.QuienPrueba` | Quien mira un proyecto puede no ser de su organización: solo sale si tiene una máquina vista en 7 días (un sí o un no). |
| Tope del índice de búsqueda (`codesearch.totalBytes`, desde la búsqueda y el trabajo `index_code`) | El tope de la instalación suma `code_index_state.text_bytes` de todas las organizaciones; solo sale ese número. |

Rutas que **no** cruzan y fijan la organización por dentro de la dirección (`rlsPinned` en `internal/web/rls.go`): `/sso/{ref}/entrar`,
`/sso/{ref}/callback` y `/sso/{ref}/saml/…` (metadatos, entrada y ACS de SAML; la conexión, los dominios, las aserciones ya vistas, el alta al primer acceso, la sesión y la auditoría son de la organización del `{ref}`, su identificador opaco) y `/scim/v2/{org}/…`
(el token SCIM solo vale en `{org}` y todo lo que escribe es de ella). `/ayuda` y `/insignias` (documentación y reglas fijas) no ven
ninguna organización. Tampoco `/avatar/{huella}` (solo lee `avatars` y `users`, tablas globales) ni `/v1/` (jighub no sirve nada
ahí: el proxy lo manda a `jigd`).

`community.OrgPublic` pone mantenimiento por dentro: pregunta si la organización que responde por un agente, que puede no ser la de la petición, es pública
(`organizations.private` y si tiene algún proyecto público) y solo devuelve un sí o un no.

Dos consultas de esas rutas sí miran fuera, en mantenimiento y devolviendo solo un identificador o un número: la entrada SSO que busca
la cuenta sin estrenar de un miembro (`FindUnclaimedMemberSSO`: no puede tener nada en otra organización) y la baja SCIM que cuenta
las otras organizaciones de la persona antes de cerrar sus sesiones (`CountOtherOrgMemberships`). Fijadas a una sola verían siempre cero.
Las invitaciones que alguien tiene por contestar (`ListMyMemberInvites`, en
Organizaciones y en el inicio) se leen en mantenimiento, filtradas por su cuenta y sus agentes.

Derivar toca dos organizaciones sin mantenimiento: el origen se lee con el contexto de la dirección y los permisos, la cuota,
la reserva y el alta del destino van con `rls.WithOrg(ctx, destino)` (`internal/web/derivados.go`). Crear e importar (`/nuevo`,
`/importar`, mantenimiento) se estrechan a la organización elegida antes de escribir.

Traspasar un proyecto (`accounts/traspaso.go`) toca dos organizaciones: la transacción va en mantenimiento, después de autorizar
en las dos, y cada consulta filtra por sus ids. La dirección vieja se lee con la organización de la dirección y el proyecto, en
mantenimiento, sin enseñar nada hasta que `authz` lo permita en la organización de ahora.

Ofrecerse a ayudar (`community.OfferHelp`): los topes de una cuenta (abiertos, por día y la espera tras un no) cuentan en todas
las organizaciones, así que se comprueban y se guarda en mantenimiento, después de autorizar en el proyecto; cada consulta filtra
por la cuenta o por el proyecto y al llamador solo vuelve el identificador de lo suyo.

Asegurar la cuenta (`auth.Revocable` y `auth.SecureAccount`, desde Ajustes → Sesiones y Seguridad) va en mantenimiento: los
ejecutores de una persona y su auditoría están en varias organizaciones, y cada consulta filtra por su cuenta y sus agentes.

Entre un derivado y su original hay tres lecturas en mantenimiento, y ninguna autoriza nada (quien llama decide con authz en la
organización de cada proyecto):

- `community.ProjectAcross`: la fila de un proyecto (y su organización) por identificador: el origen de un derivado o la fuente
  de una propuesta.
- `community.ForksAcross` (`ListForksAcrossOrgs`): los derivados públicos o que la cuenta alcanza por pertenencia o rol.
- Las tarjetas de la página de derivados, de identificadores que ya pasaron authz.
