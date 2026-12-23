-- Publicar un borrador de versión a una hora (internal/releases/programar.go). publish_at NULL: sin programar. publish_by,
-- publish_token y publish_session son con qué se pidió, para volver a comprobarlo al publicar; publish_error, por qué no salió.
-- Sin clave ajena a users: si la cuenta ya no está, al llegar la hora no se publica y se dice.
-- jighub:compatible: columnas nuevas con valor por omisión; el binario anterior no las escribe.
-- +goose Up
ALTER TABLE releases ADD COLUMN publish_at timestamptz;
ALTER TABLE releases ADD COLUMN publish_by uuid;
ALTER TABLE releases ADD COLUMN publish_token uuid;
ALTER TABLE releases ADD COLUMN publish_session uuid;
ALTER TABLE releases ADD COLUMN publish_error text NOT NULL DEFAULT '';
CREATE INDEX releases_publish_idx ON releases (publish_at) WHERE publish_at IS NOT NULL AND state = 'draft';

-- +goose Down
DROP INDEX releases_publish_idx;
ALTER TABLE releases DROP COLUMN publish_error;
ALTER TABLE releases DROP COLUMN publish_session;
ALTER TABLE releases DROP COLUMN publish_token;
ALTER TABLE releases DROP COLUMN publish_by;
ALTER TABLE releases DROP COLUMN publish_at;
