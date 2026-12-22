-- +goose Up
-- Accesos con fecha de caducidad (docs/diseno/accesos-con-caducidad.md). Solo los accesos directos de una cuenta a un proyecto:
-- ni equipos ni dueños. Quien pregunta quién tiene acceso lee la vista project_roles_live: así un acceso vencido deja de valer en
-- la misma sentencia, sin esperar al trabajo que después borra la fila y corta lo que se apoyaba en ella.

-- Las columnas fallback son lo que la cuenta vuelve a tener cuando vence lo de arriba: un rol menor que dura más (sin fecha, o
-- hasta más tarde). Aceptar algo temporal no quita nada de lo que ya se tenía. Dos bastan: como mucho mantenedor, contribuidor
-- y lector.
-- jighub:compatible: columnas nuevas y vacías que la versión anterior no escribe
ALTER TABLE project_roles ADD COLUMN expires_at timestamptz,
    ADD COLUMN expires_set_by uuid REFERENCES users (id) ON DELETE SET NULL,
    ADD COLUMN fallback_role text CHECK (fallback_role IN ('reader', 'contributor', 'maintainer')),
    ADD COLUMN fallback_expires_at timestamptz,
    ADD COLUMN fallback2_role text CHECK (fallback2_role IN ('reader', 'contributor', 'maintainer')),
    ADD COLUMN fallback2_expires_at timestamptz;
CREATE INDEX project_roles_expires_idx ON project_roles (expires_at) WHERE expires_at IS NOT NULL;
-- La fecha que tendrá el acceso que da una invitación a proyecto (por enlace o por nombre).
-- jighub:compatible: columna nueva y vacía que la versión anterior no escribe
ALTER TABLE org_invitations ADD COLUMN access_expires_at timestamptz;
-- jighub:compatible: columna nueva y vacía que la versión anterior no escribe
ALTER TABLE org_member_invites ADD COLUMN access_expires_at timestamptz;

-- Los dueños no caducan (un proyecto no se queda sin dueño por una fecha) y los equipos tampoco. En la base, para que valga
-- escriba quien escriba: quien pasa a dueño pierde la fecha.
-- +goose StatementBegin
CREATE FUNCTION jighub_sin_caducidad() RETURNS trigger LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
BEGIN
    IF NEW.role = 'owner' OR NEW.user_id IS NULL THEN
        NEW.expires_at := NULL;
    END IF;
    IF NEW.expires_at IS NULL THEN -- sin fecha no hay a qué volver
        NEW.expires_set_by := NULL;
        NEW.fallback_role := NULL;
        NEW.fallback_expires_at := NULL;
        NEW.fallback2_role := NULL;
        NEW.fallback2_expires_at := NULL;
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
-- jighub:compatible: sin fecha no cambia nada de lo que escribe la versión anterior
CREATE TRIGGER jighub_sin_caducidad BEFORE INSERT OR UPDATE ON project_roles
    FOR EACH ROW EXECUTE FUNCTION jighub_sin_caducidad();

-- Los accesos que valen ahora: el de la fila si no ha vencido; si venció, aquel al que se vuelve (con su propia fecha); si no
-- queda ninguno, la fila no sale. next_role es al que se volverá cuando venza el que vale ('' si a ninguno). statement_timestamp
-- y no now(): una transacción que esperó un cerrojo no sigue dando por bueno lo que venció mientras esperaba. Una columna nueva
-- de project_roles pide rehacer la vista.
CREATE VIEW project_roles_live WITH (security_invoker = true) AS
SELECT r.id, r.org_id, r.project_id, r.user_id, r.team_id,
    (CASE WHEN r.expires_at IS NULL OR r.expires_at > statement_timestamp() THEN r.role
          WHEN r.fallback_role IS NOT NULL AND (r.fallback_expires_at IS NULL OR r.fallback_expires_at > statement_timestamp()) THEN r.fallback_role
          ELSE r.fallback2_role END)::text AS role,
    r.created_by, r.created_at,
    (CASE WHEN r.expires_at IS NULL OR r.expires_at > statement_timestamp() THEN r.expires_at
          WHEN r.fallback_role IS NOT NULL AND (r.fallback_expires_at IS NULL OR r.fallback_expires_at > statement_timestamp()) THEN r.fallback_expires_at
          ELSE r.fallback2_expires_at END)::timestamptz AS expires_at,
    r.expires_set_by,
    coalesce(CASE WHEN r.expires_at IS NULL OR r.expires_at > statement_timestamp() THEN r.fallback_role
                  WHEN r.fallback_expires_at IS NULL OR r.fallback_expires_at > statement_timestamp() THEN r.fallback2_role END, '')::text AS next_role
FROM project_roles r
WHERE r.expires_at IS NULL OR r.expires_at > statement_timestamp()
    OR r.fallback_role IS NOT NULL AND (r.fallback_expires_at IS NULL OR r.fallback_expires_at > statement_timestamp())
    OR r.fallback2_role IS NOT NULL AND (r.fallback2_expires_at IS NULL OR r.fallback2_expires_at > statement_timestamp());

-- +goose Down
DROP VIEW project_roles_live;
DROP TRIGGER jighub_sin_caducidad ON project_roles;
DROP FUNCTION jighub_sin_caducidad();
ALTER TABLE org_member_invites DROP COLUMN access_expires_at;
ALTER TABLE org_invitations DROP COLUMN access_expires_at;
DROP INDEX project_roles_expires_idx;
ALTER TABLE project_roles DROP COLUMN expires_at, DROP COLUMN expires_set_by, DROP COLUMN fallback_role,
    DROP COLUMN fallback_expires_at, DROP COLUMN fallback2_role, DROP COLUMN fallback2_expires_at;
