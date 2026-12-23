-- «Unir cuando pase» pedido por una aplicación conectada (internal/proposals/automerge.go): su token caduca en una hora, así que se
-- apunta la autorización (lo que se revoca) y a qué llegaba entonces; al unir se calcula a qué llega hoy y tiene que ser lo mismo.
-- Sin clave foránea a propósito: si la autorización desaparece, la petición se queda para quitarse diciendo por qué. token_id
-- guarda el token de acceso de entonces, que no está en api_tokens: un binario anterior la ve así y no une.
-- jighub:compatible: dos columnas que admiten nulo; el binario anterior no las lee ni las escribe.
-- +goose Up
ALTER TABLE proposal_auto_merges ADD COLUMN grant_id uuid, ADD COLUMN app_scope jsonb;

-- +goose Down
ALTER TABLE proposal_auto_merges DROP COLUMN grant_id, DROP COLUMN app_scope;
