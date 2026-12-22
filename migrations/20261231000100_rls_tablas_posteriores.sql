-- +goose Up
-- Aislamiento por organización de las tablas que entraron en el tronco con una versión menor que 20261231000000 DESPUÉS de
-- escribirse esa migración (patrocinio, espejo entrante, discusiones avanzadas, migraciones desde GitHub, perfil completo, SSO y
-- SCIM, notas de incidente, suscripciones de conversación, troncos de propuesta). Una migración de versión menor no puede llamar a
-- jighub_rls_aplicar (todavía no existe), así que se aplican aquí con el mismo mecanismo: ver «Tabla nueva» en
-- docs/CUENTAS-Y-PERMISOS.md. Las tablas nuevas de ahora en adelante llevan su propia llamada en su migración.
-- Corre con `jighub.bypass` (el relleno de org_id lee todas las organizaciones) solo dentro de esta transacción.
SELECT set_config('jighub.bypass', 'on', true);

-- Las que ya traían `org_id` propio. sso_connections, scim_tokens y scim_resources ya tenían su política; org_domains no (el
-- dominio verificado se busca solo desde POST /sso/entrar, que corre en mantenimiento). La llamada es idempotente.
SELECT jighub_rls_aplicar('sso_connections', NULL, NULL, 'estricta');
SELECT jighub_rls_aplicar('org_domains', NULL, NULL, 'estricta');
SELECT jighub_rls_aplicar('scim_tokens', NULL, NULL, 'estricta');
SELECT jighub_rls_aplicar('scim_resources', NULL, NULL, 'estricta');
SELECT jighub_rls_aplicar('project_mirrors', NULL, NULL, 'estricta');
SELECT jighub_rls_aplicar('migrations', NULL, NULL, 'estricta');

-- Hijas de un proyecto.
SELECT jighub_rls_aplicar('conv_subscriptions', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('incident_notes', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('pull_imports', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('pull_import_comments', 'project_id', 'projects', 'estricta');

-- Hijas de otra tabla ya aislada (el padre va antes: el relleno copia su org_id).
SELECT jighub_rls_aplicar('discussion_poll_options', 'discussion_id', 'discussions', 'estricta');
SELECT jighub_rls_aplicar('discussion_poll_votes', 'discussion_id', 'discussions', 'estricta');
SELECT jighub_rls_aplicar('discussion_votes', 'discussion_id', 'discussions', 'estricta');
SELECT jighub_rls_aplicar('proposal_trunks', 'proposal_id', 'proposals', 'estricta');
SELECT jighub_rls_aplicar('project_mirror_runs', 'mirror_id', 'project_mirrors', 'estricta');
SELECT jighub_rls_aplicar('migration_steps', 'migration_id', 'migrations', 'estricta');
SELECT jighub_rls_aplicar('migration_notes', 'migration_id', 'migrations', 'estricta');

-- Patrocinio: el perfil de patrocinio es de una persona (org_id nulo) o de una organización. Los de persona los ve cualquier
-- contexto (lista «a quién patrocino», página /u/{persona}/patrocinar); los de una organización, el suyo y el mantenimiento.
SELECT jighub_rls_aplicar('sponsor_profiles', NULL, NULL, 'compartida');
SELECT jighub_rls_aplicar('sponsor_tiers', 'profile_id', 'sponsor_profiles', 'compartida');
SELECT jighub_rls_aplicar('sponsorships', 'profile_id', 'sponsor_profiles', 'compartida');

-- No llevan org_id a propósito (tablas globales, ver docs/diseno/RLS-INVENTARIO.md): profile_links, profile_status,
-- project_lists y project_list_items (la ficha de una persona y sus listas de proyectos, que cruzan organizaciones).

-- +goose Down
SELECT jighub_rls_quitar('sponsorships');
SELECT jighub_rls_quitar('sponsor_tiers');
SELECT jighub_rls_quitar('sponsor_profiles');
SELECT jighub_rls_quitar('migration_notes');
SELECT jighub_rls_quitar('migration_steps');
SELECT jighub_rls_quitar('project_mirror_runs');
SELECT jighub_rls_quitar('proposal_trunks');
SELECT jighub_rls_quitar('discussion_votes');
SELECT jighub_rls_quitar('discussion_poll_votes');
SELECT jighub_rls_quitar('discussion_poll_options');
SELECT jighub_rls_quitar('pull_import_comments');
SELECT jighub_rls_quitar('pull_imports');
SELECT jighub_rls_quitar('incident_notes');
SELECT jighub_rls_quitar('conv_subscriptions');
SELECT jighub_rls_quitar('migrations');
SELECT jighub_rls_quitar('project_mirrors');
SELECT jighub_rls_quitar('org_domains');
-- sso_connections, scim_tokens y scim_resources conservan la política con la que nacieron.
-- Las tablas con org_id derivado lo pierden (se recalcula al volver a subir); las que ya lo traían lo conservan.
ALTER TABLE sponsorships DROP COLUMN IF EXISTS org_id;
ALTER TABLE sponsor_tiers DROP COLUMN IF EXISTS org_id;
ALTER TABLE migration_notes DROP COLUMN IF EXISTS org_id;
ALTER TABLE migration_steps DROP COLUMN IF EXISTS org_id;
ALTER TABLE project_mirror_runs DROP COLUMN IF EXISTS org_id;
ALTER TABLE proposal_trunks DROP COLUMN IF EXISTS org_id;
ALTER TABLE discussion_votes DROP COLUMN IF EXISTS org_id;
ALTER TABLE discussion_poll_votes DROP COLUMN IF EXISTS org_id;
ALTER TABLE discussion_poll_options DROP COLUMN IF EXISTS org_id;
ALTER TABLE pull_import_comments DROP COLUMN IF EXISTS org_id;
ALTER TABLE pull_imports DROP COLUMN IF EXISTS org_id;
ALTER TABLE incident_notes DROP COLUMN IF EXISTS org_id;
ALTER TABLE conv_subscriptions DROP COLUMN IF EXISTS org_id;
