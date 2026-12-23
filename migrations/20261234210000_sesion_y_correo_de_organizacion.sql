-- +goose Up
-- Dos políticas de organización, apagadas por omisión (internal/accounts/sesion_y_correo.go):
--   session_max_hours: horas que vale una sesión web para abrir lo de la organización desde que su dueña demostró quién es
--   (entrar, confirmar que es ella o entrar por el SSO de la organización). 0 es sin límite.
--   mail_verified_domains_only: los avisos por correo de la organización solo salen a direcciones de sus dominios
--   verificados.
-- Van en `organizations`, como require_sso y require_strong_auth: la decisión de acceso las lee sin depender del alcance RLS.
-- jighub:compatible: columnas nuevas con valor por omisión y apagadas; la versión anterior no las escribe ni las mira.
ALTER TABLE organizations
    ADD COLUMN session_max_hours integer NOT NULL DEFAULT 0 CHECK (session_max_hours = 0 OR session_max_hours BETWEEN 2 AND 720),
    ADD COLUMN mail_verified_domains_only boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE organizations DROP COLUMN mail_verified_domains_only, DROP COLUMN session_max_hours;
