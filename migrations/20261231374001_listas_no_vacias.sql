-- +goose Up
-- Una lista vacía se lee como «todo» (internal/authz), así que un token o una autorización viva no puede quedar con la lista
-- vaciada: sin lista es NULL. NOT VALID: manda en lo que se escribe desde ahora y no revisa lo guardado, así subir no falla.
-- jighub:compatible: la versión anterior guarda NULL cuando no hay lista, y NOT VALID no recorre la tabla
ALTER TABLE api_tokens ADD CONSTRAINT api_tokens_listas
    CHECK (revoked_at IS NOT NULL OR cardinality(project_ids) IS DISTINCT FROM 0) NOT VALID;
-- jighub:compatible: la versión anterior guarda NULL cuando no hay lista, y NOT VALID no recorre la tabla
ALTER TABLE oauth_grants ADD CONSTRAINT oauth_grants_listas
    CHECK (revoked_at IS NOT NULL OR (cardinality(org_ids) IS DISTINCT FROM 0 AND cardinality(project_ids) IS DISTINCT FROM 0)) NOT VALID;
-- jighub:compatible: la versión anterior guarda NULL cuando no hay lista, y NOT VALID no recorre la tabla
ALTER TABLE oauth_codes ADD CONSTRAINT oauth_codes_listas
    CHECK (cardinality(org_ids) IS DISTINCT FROM 0 AND cardinality(project_ids) IS DISTINCT FROM 0) NOT VALID;

-- +goose Down
ALTER TABLE oauth_codes DROP CONSTRAINT oauth_codes_listas;
ALTER TABLE oauth_grants DROP CONSTRAINT oauth_grants_listas;
ALTER TABLE api_tokens DROP CONSTRAINT api_tokens_listas;
