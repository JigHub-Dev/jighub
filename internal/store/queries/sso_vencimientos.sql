-- name: SetSSOSecretExpiry :exec
UPDATE sso_connections SET client_secret_expires = sqlc.narg(expires) WHERE id = sqlc.arg(id);

-- name: SetSAMLCertExpiry :exec
UPDATE sso_connections SET saml_idp_cert_expires = sqlc.narg(expires) WHERE id = sqlc.arg(id);
