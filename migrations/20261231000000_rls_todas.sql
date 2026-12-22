-- +goose Up
-- RLS efectiva en todas las áreas (docs/diseno/RLS-INVENTARIO.md, docs/CUENTAS-Y-PERMISOS.md «RLS en todas las rutas»).
-- Una sola migración: da `org_id` (derivado de la fila padre) y la política de aislamiento a toda tabla con datos de una
-- organización. El número va tarde a propósito: goose aplica en orden de versión y las tablas de las áreas son de
-- 20261221230000 a 20261222170001; una versión menor correría antes de que existieran.
-- Corre con `jighub.bypass` (el relleno de org_id lee y escribe todas las organizaciones) solo dentro de esta transacción.
SELECT set_config('jighub.bypass', 'on', true);

-- La política. `jighub.rls = 'on'` la activa (en modo cloud la fija la propia aplicación en cada conexión, ver internal/rls);
-- entonces una fila se ve si su organización es `jighub.org_id`, está en la lista `jighub.org_ids` o la petición es de
-- mantenimiento (`jighub.bypass = 'on'`). Sin contexto no se ve nada: NULL no es igual a nada.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_rls_ok(row_org uuid) RETURNS boolean LANGUAGE sql STABLE AS $$
    SELECT coalesce(current_setting('jighub.rls', true), 'off') <> 'on'
        OR coalesce(current_setting('jighub.bypass', true), 'off') = 'on'
        OR row_org = nullif(current_setting('jighub.org_id', true), '')::uuid
        OR row_org::text = ANY (string_to_array(coalesce(current_setting('jighub.org_ids', true), ''), ','))
$$;
-- +goose StatementEnd

-- Para las tablas donde `org_id` nulo significa «de nadie» (eventos y avisos sin proyecto, colecciones de la instalación):
-- esas filas las ve cualquier contexto; las de una organización, solo su contexto.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_rls_ok_o_nulo(row_org uuid) RETURNS boolean LANGUAGE sql STABLE AS $$
    SELECT row_org IS NULL OR jighub_rls_ok(row_org)
$$;
-- +goose StatementEnd

-- Pone una tabla bajo aislamiento por organización. Es idempotente y la deben llamar las migraciones de toda tabla nueva con
-- datos de una organización (ver «Tabla nueva» en docs/CUENTAS-Y-PERMISOS.md):
--   tabla   la tabla;
--   columna columna que apunta a la fila padre (NULL si la tabla ya trae org_id y lo escribe quien inserta);
--   padre   tabla padre, con `id` como clave (`projects` para casi todas); su org_id se copia en cada INSERT (trigger);
--   modo    'estricta'    org_id NOT NULL, solo se ve en su organización;
--           'anulable'    org_id puede ser NULL y esas filas solo las ve el mantenimiento;
--           'compartida'  org_id puede ser NULL y esas filas las ve cualquier contexto.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_rls_aplicar(tabla text, columna text, padre text, modo text) RETURNS void LANGUAGE plpgsql AS $fn$
DECLARE
    fn text := 'jighub_org_de_' || tabla;
    quien text := CASE modo WHEN 'compartida' THEN 'jighub_rls_ok_o_nulo' ELSE 'jighub_rls_ok' END;
    msg text;
BEGIN
    IF modo NOT IN ('estricta', 'anulable', 'compartida') THEN
        RAISE EXCEPTION 'jighub_rls_aplicar: modo % desconocido', modo;
    END IF;
    IF to_regclass(tabla) IS NULL THEN
        RAISE NOTICE 'jighub_rls_aplicar: la tabla % no existe, se salta', tabla;
        RETURN;
    END IF;
    EXECUTE format('ALTER TABLE %I ADD COLUMN IF NOT EXISTS org_id uuid', tabla);
    IF columna IS NOT NULL THEN
        EXECUTE format('UPDATE %I t SET org_id = p.org_id FROM %I p WHERE p.id = t.%I AND t.org_id IS NULL', tabla, padre, columna);
        msg := format('jighub: %s.%s apunta a una fila de %s que no existe o no se ve desde esta organización (¿falta el contexto de organización?)', tabla, columna, padre);
        EXECUTE format($f$
            CREATE OR REPLACE FUNCTION %1$I() RETURNS trigger LANGUAGE plpgsql AS $b$
            BEGIN
                SELECT org_id INTO NEW.org_id FROM %2$I WHERE id = NEW.%3$I;
                IF NEW.org_id IS NULL AND NEW.%3$I IS NOT NULL AND %4$L = 'estricta' THEN
                    RAISE EXCEPTION %5$L USING ERRCODE = 'foreign_key_violation';
                END IF;
                RETURN NEW;
            END $b$$f$, fn, padre, columna, modo, msg);
        EXECUTE format('DROP TRIGGER IF EXISTS a_org_id ON %I', tabla);
        EXECUTE format('CREATE TRIGGER a_org_id BEFORE INSERT ON %I FOR EACH ROW EXECUTE FUNCTION %I()', tabla, fn);
    END IF;
    IF modo = 'estricta' THEN
        EXECUTE format('DELETE FROM %I WHERE org_id IS NULL', tabla); -- huérfanas sin clave foránea: basura
        EXECUTE format('ALTER TABLE %I ALTER COLUMN org_id SET NOT NULL', tabla);
    END IF;
    EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', tabla);
    EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', tabla);
    EXECUTE format('DROP POLICY IF EXISTS aislada_por_org ON %I', tabla);
    EXECUTE format('CREATE POLICY aislada_por_org ON %I USING (%I(org_id)) WITH CHECK (%I(org_id))', tabla, quien, quien);
END $fn$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_rls_quitar(tabla text) RETURNS void LANGUAGE plpgsql AS $$
BEGIN
    IF to_regclass(tabla) IS NULL THEN RETURN; END IF;
    EXECUTE format('DROP POLICY IF EXISTS aislada_por_org ON %I', tabla);
    EXECUTE format('ALTER TABLE %I NO FORCE ROW LEVEL SECURITY', tabla);
    EXECUTE format('ALTER TABLE %I DISABLE ROW LEVEL SECURITY', tabla);
    EXECUTE format('DROP TRIGGER IF EXISTS a_org_id ON %I', tabla);
    EXECUTE format('DROP FUNCTION IF EXISTS %I()', 'jighub_org_de_' || tabla);
END $$;
-- +goose StatementEnd

-- ---- Auditoría: leer solo lo de su organización; escribir también lo que no es de ninguna (cambios de perfil, de la
-- instalación). Nadie actualiza ni borra (triggers de 20261221160000).
DROP POLICY IF EXISTS aislada_por_org ON audit_events;
CREATE POLICY lectura_por_org ON audit_events FOR SELECT USING (jighub_rls_ok(org_id));
CREATE POLICY alta_por_org ON audit_events FOR INSERT WITH CHECK (org_id IS NULL OR jighub_rls_ok(org_id));

-- ---- El resto de tablas ----
SELECT jighub_rls_aplicar('appeals', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('blame_cache', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('change_checks', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('code_file', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('code_index_state', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('collection_items', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('conv_comments', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('conv_events', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('conv_links', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('conv_moderation', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('conv_notices', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('conv_refs', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('discussion_categories', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('discussions', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('file_views', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('incident_owners', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('interaction_limits', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('issue_import_comments', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('issue_imports', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('issue_land_links', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('issue_scan_state', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('issue_transfers', 'from_project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('issues', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('label_applications', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('land_reviews', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('milestones', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('path_touch', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('profile_pins', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('project_blocks', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('project_conduct', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('project_interaction', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('project_numbers', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('project_subscriptions', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('proposal_settings', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('proposals', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('releases', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('review_requests', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('sanctions', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('stars', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('symbol_def', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('symbol_file', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('trunk_grafts', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('trunk_index', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('trunk_index_state', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('trunk_settings', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('trunks', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('verify_runs', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('events', 'project_id', 'projects', 'compartida');
SELECT jighub_rls_aplicar('notifications', 'project_id', 'projects', 'compartida');
SELECT jighub_rls_aplicar('reports', 'project_id', 'projects', 'anulable');
SELECT jighub_rls_aplicar('labels', NULL, NULL, 'estricta');
SELECT jighub_rls_aplicar('labels_seeded', NULL, NULL, 'estricta');
SELECT jighub_rls_aplicar('board_numbers', NULL, NULL, 'estricta');
SELECT jighub_rls_aplicar('boards', NULL, NULL, 'estricta');
SELECT jighub_rls_aplicar('webhooks', NULL, NULL, 'estricta');
SELECT jighub_rls_aplicar('project_imports', NULL, NULL, 'estricta');
SELECT jighub_rls_aplicar('collections', NULL, NULL, 'compartida');
SELECT jighub_rls_aplicar('project_tombstones', NULL, NULL, 'anulable');
SELECT jighub_rls_aplicar('board_fields', 'board_id', 'boards', 'estricta');
SELECT jighub_rls_aplicar('board_options', 'field_id', 'board_fields', 'estricta');
SELECT jighub_rls_aplicar('board_rules', 'board_id', 'boards', 'estricta');
SELECT jighub_rls_aplicar('board_views', 'board_id', 'boards', 'estricta');
SELECT jighub_rls_aplicar('board_iterations', 'field_id', 'board_fields', 'estricta');
SELECT jighub_rls_aplicar('board_items', 'board_id', 'boards', 'estricta');
SELECT jighub_rls_aplicar('board_values', 'item_id', 'board_items', 'estricta');
SELECT jighub_rls_aplicar('change_check_history', 'check_id', 'change_checks', 'estricta');
SELECT jighub_rls_aplicar('conv_revisions', 'comment_id', 'conv_comments', 'estricta');
SELECT jighub_rls_aplicar('conv_reactions', 'comment_id', 'conv_comments', 'estricta');
SELECT jighub_rls_aplicar('issue_assignees', 'issue_id', 'issues', 'estricta');
SELECT jighub_rls_aplicar('issue_blocks', 'blocker_id', 'issues', 'estricta');
SELECT jighub_rls_aplicar('issue_parents', 'child_id', 'issues', 'estricta');
SELECT jighub_rls_aplicar('project_import_authors', 'import_id', 'project_imports', 'estricta');
SELECT jighub_rls_aplicar('proposal_revisions', 'proposal_id', 'proposals', 'estricta');
SELECT jighub_rls_aplicar('proposal_changes', 'revision_id', 'proposal_revisions', 'estricta');
SELECT jighub_rls_aplicar('proposal_checks', 'proposal_id', 'proposals', 'estricta');
SELECT jighub_rls_aplicar('release_assets', 'release_id', 'releases', 'estricta');
SELECT jighub_rls_aplicar('release_attachments', 'release_id', 'releases', 'estricta');
SELECT jighub_rls_aplicar('release_downloads', 'release_id', 'releases', 'estricta');
SELECT jighub_rls_aplicar('webhook_deliveries', 'webhook_id', 'webhooks', 'estricta');

-- +goose Down
SELECT set_config('jighub.bypass', 'on', true);
SELECT jighub_rls_quitar('webhook_deliveries');
SELECT jighub_rls_quitar('release_downloads');
SELECT jighub_rls_quitar('release_attachments');
SELECT jighub_rls_quitar('release_assets');
SELECT jighub_rls_quitar('proposal_checks');
SELECT jighub_rls_quitar('proposal_changes');
SELECT jighub_rls_quitar('proposal_revisions');
SELECT jighub_rls_quitar('project_import_authors');
SELECT jighub_rls_quitar('issue_parents');
SELECT jighub_rls_quitar('issue_blocks');
SELECT jighub_rls_quitar('issue_assignees');
SELECT jighub_rls_quitar('conv_reactions');
SELECT jighub_rls_quitar('conv_revisions');
SELECT jighub_rls_quitar('change_check_history');
SELECT jighub_rls_quitar('board_values');
SELECT jighub_rls_quitar('board_items');
SELECT jighub_rls_quitar('board_iterations');
SELECT jighub_rls_quitar('board_views');
SELECT jighub_rls_quitar('board_rules');
SELECT jighub_rls_quitar('board_options');
SELECT jighub_rls_quitar('board_fields');
SELECT jighub_rls_quitar('project_tombstones');
SELECT jighub_rls_quitar('collections');
SELECT jighub_rls_quitar('project_imports');
SELECT jighub_rls_quitar('webhooks');
SELECT jighub_rls_quitar('boards');
SELECT jighub_rls_quitar('board_numbers');
SELECT jighub_rls_quitar('labels_seeded');
SELECT jighub_rls_quitar('labels');
SELECT jighub_rls_quitar('reports');
SELECT jighub_rls_quitar('notifications');
SELECT jighub_rls_quitar('events');
SELECT jighub_rls_quitar('verify_runs');
SELECT jighub_rls_quitar('trunks');
SELECT jighub_rls_quitar('trunk_settings');
SELECT jighub_rls_quitar('trunk_index_state');
SELECT jighub_rls_quitar('trunk_index');
SELECT jighub_rls_quitar('trunk_grafts');
SELECT jighub_rls_quitar('symbol_file');
SELECT jighub_rls_quitar('symbol_def');
SELECT jighub_rls_quitar('stars');
SELECT jighub_rls_quitar('sanctions');
SELECT jighub_rls_quitar('review_requests');
SELECT jighub_rls_quitar('releases');
SELECT jighub_rls_quitar('proposals');
SELECT jighub_rls_quitar('proposal_settings');
SELECT jighub_rls_quitar('project_subscriptions');
SELECT jighub_rls_quitar('project_numbers');
SELECT jighub_rls_quitar('project_interaction');
SELECT jighub_rls_quitar('project_conduct');
SELECT jighub_rls_quitar('project_blocks');
SELECT jighub_rls_quitar('profile_pins');
SELECT jighub_rls_quitar('path_touch');
SELECT jighub_rls_quitar('milestones');
SELECT jighub_rls_quitar('land_reviews');
SELECT jighub_rls_quitar('label_applications');
SELECT jighub_rls_quitar('issues');
SELECT jighub_rls_quitar('issue_transfers');
SELECT jighub_rls_quitar('issue_scan_state');
SELECT jighub_rls_quitar('issue_land_links');
SELECT jighub_rls_quitar('issue_imports');
SELECT jighub_rls_quitar('issue_import_comments');
SELECT jighub_rls_quitar('interaction_limits');
SELECT jighub_rls_quitar('incident_owners');
SELECT jighub_rls_quitar('file_views');
SELECT jighub_rls_quitar('discussions');
SELECT jighub_rls_quitar('discussion_categories');
SELECT jighub_rls_quitar('conv_refs');
SELECT jighub_rls_quitar('conv_notices');
SELECT jighub_rls_quitar('conv_moderation');
SELECT jighub_rls_quitar('conv_links');
SELECT jighub_rls_quitar('conv_events');
SELECT jighub_rls_quitar('conv_comments');
SELECT jighub_rls_quitar('collection_items');
SELECT jighub_rls_quitar('code_index_state');
SELECT jighub_rls_quitar('code_file');
SELECT jighub_rls_quitar('change_checks');
SELECT jighub_rls_quitar('blame_cache');
SELECT jighub_rls_quitar('appeals');
DROP POLICY IF EXISTS lectura_por_org ON audit_events;
DROP POLICY IF EXISTS alta_por_org ON audit_events;
CREATE POLICY aislada_por_org ON audit_events USING (jighub_rls_ok(org_id)) WITH CHECK (jighub_rls_ok(org_id));
-- Las tablas con org_id derivado lo pierden (se recalcula al volver a subir); las que ya lo traían lo conservan.
ALTER TABLE webhook_deliveries DROP COLUMN IF EXISTS org_id;
ALTER TABLE release_downloads DROP COLUMN IF EXISTS org_id;
ALTER TABLE release_attachments DROP COLUMN IF EXISTS org_id;
ALTER TABLE release_assets DROP COLUMN IF EXISTS org_id;
ALTER TABLE proposal_checks DROP COLUMN IF EXISTS org_id;
ALTER TABLE proposal_changes DROP COLUMN IF EXISTS org_id;
ALTER TABLE proposal_revisions DROP COLUMN IF EXISTS org_id;
ALTER TABLE project_import_authors DROP COLUMN IF EXISTS org_id;
ALTER TABLE issue_parents DROP COLUMN IF EXISTS org_id;
ALTER TABLE issue_blocks DROP COLUMN IF EXISTS org_id;
ALTER TABLE issue_assignees DROP COLUMN IF EXISTS org_id;
ALTER TABLE conv_reactions DROP COLUMN IF EXISTS org_id;
ALTER TABLE conv_revisions DROP COLUMN IF EXISTS org_id;
ALTER TABLE change_check_history DROP COLUMN IF EXISTS org_id;
ALTER TABLE board_values DROP COLUMN IF EXISTS org_id;
ALTER TABLE board_items DROP COLUMN IF EXISTS org_id;
ALTER TABLE board_iterations DROP COLUMN IF EXISTS org_id;
ALTER TABLE board_views DROP COLUMN IF EXISTS org_id;
ALTER TABLE board_rules DROP COLUMN IF EXISTS org_id;
ALTER TABLE board_options DROP COLUMN IF EXISTS org_id;
ALTER TABLE board_fields DROP COLUMN IF EXISTS org_id;
ALTER TABLE reports DROP COLUMN IF EXISTS org_id;
ALTER TABLE notifications DROP COLUMN IF EXISTS org_id;
ALTER TABLE events DROP COLUMN IF EXISTS org_id;
ALTER TABLE verify_runs DROP COLUMN IF EXISTS org_id;
ALTER TABLE trunks DROP COLUMN IF EXISTS org_id;
ALTER TABLE trunk_settings DROP COLUMN IF EXISTS org_id;
ALTER TABLE trunk_index_state DROP COLUMN IF EXISTS org_id;
ALTER TABLE trunk_index DROP COLUMN IF EXISTS org_id;
ALTER TABLE trunk_grafts DROP COLUMN IF EXISTS org_id;
ALTER TABLE symbol_file DROP COLUMN IF EXISTS org_id;
ALTER TABLE symbol_def DROP COLUMN IF EXISTS org_id;
ALTER TABLE stars DROP COLUMN IF EXISTS org_id;
ALTER TABLE sanctions DROP COLUMN IF EXISTS org_id;
ALTER TABLE review_requests DROP COLUMN IF EXISTS org_id;
ALTER TABLE releases DROP COLUMN IF EXISTS org_id;
ALTER TABLE proposals DROP COLUMN IF EXISTS org_id;
ALTER TABLE proposal_settings DROP COLUMN IF EXISTS org_id;
ALTER TABLE project_subscriptions DROP COLUMN IF EXISTS org_id;
ALTER TABLE project_numbers DROP COLUMN IF EXISTS org_id;
ALTER TABLE project_interaction DROP COLUMN IF EXISTS org_id;
ALTER TABLE project_conduct DROP COLUMN IF EXISTS org_id;
ALTER TABLE project_blocks DROP COLUMN IF EXISTS org_id;
ALTER TABLE profile_pins DROP COLUMN IF EXISTS org_id;
ALTER TABLE path_touch DROP COLUMN IF EXISTS org_id;
ALTER TABLE milestones DROP COLUMN IF EXISTS org_id;
ALTER TABLE land_reviews DROP COLUMN IF EXISTS org_id;
ALTER TABLE label_applications DROP COLUMN IF EXISTS org_id;
ALTER TABLE issues DROP COLUMN IF EXISTS org_id;
ALTER TABLE issue_transfers DROP COLUMN IF EXISTS org_id;
ALTER TABLE issue_scan_state DROP COLUMN IF EXISTS org_id;
ALTER TABLE issue_land_links DROP COLUMN IF EXISTS org_id;
ALTER TABLE issue_imports DROP COLUMN IF EXISTS org_id;
ALTER TABLE issue_import_comments DROP COLUMN IF EXISTS org_id;
ALTER TABLE interaction_limits DROP COLUMN IF EXISTS org_id;
ALTER TABLE incident_owners DROP COLUMN IF EXISTS org_id;
ALTER TABLE file_views DROP COLUMN IF EXISTS org_id;
ALTER TABLE discussions DROP COLUMN IF EXISTS org_id;
ALTER TABLE discussion_categories DROP COLUMN IF EXISTS org_id;
ALTER TABLE conv_refs DROP COLUMN IF EXISTS org_id;
ALTER TABLE conv_notices DROP COLUMN IF EXISTS org_id;
ALTER TABLE conv_moderation DROP COLUMN IF EXISTS org_id;
ALTER TABLE conv_links DROP COLUMN IF EXISTS org_id;
ALTER TABLE conv_events DROP COLUMN IF EXISTS org_id;
ALTER TABLE conv_comments DROP COLUMN IF EXISTS org_id;
ALTER TABLE collection_items DROP COLUMN IF EXISTS org_id;
ALTER TABLE code_index_state DROP COLUMN IF EXISTS org_id;
ALTER TABLE code_file DROP COLUMN IF EXISTS org_id;
ALTER TABLE change_checks DROP COLUMN IF EXISTS org_id;
ALTER TABLE blame_cache DROP COLUMN IF EXISTS org_id;
ALTER TABLE appeals DROP COLUMN IF EXISTS org_id;
CREATE OR REPLACE FUNCTION jighub_rls_ok(row_org uuid) RETURNS boolean LANGUAGE sql STABLE AS $$
    SELECT coalesce(current_setting('jighub.rls', true), 'off') <> 'on'
        OR row_org = nullif(current_setting('jighub.org_id', true), '')::uuid
$$;
DROP FUNCTION jighub_rls_ok_o_nulo(uuid);
DROP FUNCTION jighub_rls_aplicar(text, text, text, text);
DROP FUNCTION jighub_rls_quitar(text);
