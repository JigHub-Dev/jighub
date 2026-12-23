-- +goose Up
-- Los avisos de filtros guardados y de búsquedas de código guardadas corren después, en nombre de la cuenta: el que se encendió
-- con un token queda limitado a él, como las reglas automáticas. Lo que ya había sigue sin límite (token_kind vacío).
-- jighub:compatible: columnas nuevas con valor por omisión o nulas; el binario anterior las ignora.
ALTER TABLE issue_filter_alerts
    ADD COLUMN token_kind     text NOT NULL DEFAULT '' CHECK (token_kind IN ('', 'pat', 'oauth')),
    ADD COLUMN token_ref      uuid, -- sin clave ajena, como en automation_rules: si el token desaparece, se apaga
    ADD COLUMN token_perms    text[],
    ADD COLUMN token_projects uuid[],
    ADD COLUMN token_orgs     uuid[];

-- jighub:compatible: columnas nuevas con valor por omisión o nulas; el binario anterior las ignora.
ALTER TABLE code_searches
    ADD COLUMN token_kind     text NOT NULL DEFAULT '' CHECK (token_kind IN ('', 'pat', 'oauth')),
    ADD COLUMN token_ref      uuid,
    ADD COLUMN token_perms    text[],
    ADD COLUMN token_projects uuid[],
    ADD COLUMN token_orgs     uuid[],
    ADD COLUMN off_at         timestamptz; -- apagada: su token se revocó o venció

-- +goose Down
ALTER TABLE code_searches DROP COLUMN token_kind, DROP COLUMN token_ref, DROP COLUMN token_perms, DROP COLUMN token_projects,
    DROP COLUMN token_orgs, DROP COLUMN off_at;
ALTER TABLE issue_filter_alerts DROP COLUMN token_kind, DROP COLUMN token_ref, DROP COLUMN token_perms, DROP COLUMN token_projects,
    DROP COLUMN token_orgs;
