-- +goose Up
-- Mientras conviven las dos versiones, el binario anterior no conoce los techos (app_installations) ni las retiradas: hasta
-- que todo sea nuevo, «Quitar» y «Retirar» solo valen en las peticiones que atiende el nuevo.
-- «aplicaciones» pasa a ser nombre reservado. Antes de subir, comprobar que nadie lo tiene (no debe devolver filas):
--   SELECT 'cuenta' AS que, handle FROM users WHERE lower(handle) = 'aplicaciones'
--   UNION ALL SELECT 'organización', slug FROM organizations WHERE lower(slug) = 'aplicaciones';
-- Directorio de aplicaciones (docs/diseno/directorio-aplicaciones.md, internal/oauthsrv/directorio.go). Todo se añade: la
-- versión anterior sigue funcionando (no conoce la retirada de una aplicación, pero retirar también revoca sus accesos).
--
-- Aislamiento: la ficha, las capturas y la retirada son GLOBALES, como oauth_apps. La instalación es de una persona
-- (org_id nulo, la ve cualquier contexto y las consultas filtran por user_id) o de una organización (solo en la suya).

-- La ficha del directorio. revision sube con cada cambio de lo que se ve o de lo que la aplicación puede hacer: la
-- aprobación nombra la revisión que se leyó.
CREATE TABLE app_listings (
    app_id      uuid PRIMARY KEY REFERENCES oauth_apps (id) ON DELETE CASCADE,
    summary     text NOT NULL DEFAULT '' CHECK (char_length(summary) <= 140),
    details     text NOT NULL DEFAULT '' CHECK (char_length(details) <= 4000),
    category    text NOT NULL DEFAULT 'otras' CHECK (category IN ('agentes', 'ci', 'revision', 'planificacion', 'avisos', 'seguridad', 'otras')),
    help_url    text NOT NULL DEFAULT '',
    privacy_url text NOT NULL DEFAULT '',
    reasons     jsonb NOT NULL DEFAULT '{}', -- alcance -> por qué lo pide
    status      text NOT NULL DEFAULT 'borrador' CHECK (status IN ('borrador', 'pendiente', 'aprobada', 'rechazada')),
    revision    integer NOT NULL DEFAULT 1,
    review_note text NOT NULL DEFAULT '' CHECK (char_length(review_note) <= 1000),
    reviewed_by uuid REFERENCES users (id) ON DELETE SET NULL,
    reviewed_at timestamptz,
    submitted_at timestamptz,
    updated_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX app_listings_status_idx ON app_listings (status, category);

CREATE TABLE app_screenshots (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    app_id     uuid NOT NULL REFERENCES app_listings (app_id) ON DELETE CASCADE,
    alt        text NOT NULL CHECK (char_length(alt) BETWEEN 1 AND 200),
    data       bytea NOT NULL, -- JPEG recodificado
    version    text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX app_screenshots_app_idx ON app_screenshots (app_id, created_at);

-- Retirada de una aplicación de toda la instalación: mientras exista la fila no se autoriza, ni canjea, ni vale un token.
CREATE TABLE app_withdrawals (
    app_id     uuid PRIMARY KEY REFERENCES oauth_apps (id) ON DELETE CASCADE,
    reason     text NOT NULL CHECK (char_length(reason) BETWEEN 1 AND 1000),
    by_id      uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

-- Instalación: un techo sobre lo que la aplicación toca. project_ids nulo: todos. removed_at (solo organizaciones): una
-- dueña la quitó y la aplicación no toca lo de la organización hasta que se instale o apruebe otra vez.
CREATE TABLE app_installations (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    app_id       uuid NOT NULL REFERENCES oauth_apps (id) ON DELETE CASCADE,
    user_id      uuid REFERENCES users (id) ON DELETE CASCADE,
    org_id       uuid REFERENCES organizations (id) ON DELETE CASCADE,
    scopes       text[] NOT NULL,
    project_ids  uuid[],
    installed_by uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    removed_at   timestamptz,
    CONSTRAINT app_installations_owner CHECK (num_nonnulls(user_id, org_id) = 1)
);
CREATE UNIQUE INDEX app_installations_user_idx ON app_installations (user_id, app_id) WHERE user_id IS NOT NULL;
CREATE UNIQUE INDEX app_installations_org_idx ON app_installations (org_id, app_id) WHERE org_id IS NOT NULL;
CREATE INDEX app_installations_app_idx ON app_installations (app_id);
-- Los permisos que la organización leyó al aprobar: los que la aplicación pida después no valen ahí hasta aprobarla otra vez.
-- Nulo (lo que apruebe la versión anterior durante el cambio): sin techo.
ALTER TABLE oauth_org_apps ADD COLUMN scopes text[];
SELECT set_config('jighub.bypass', 'on', true);
-- jighub:compatible: solo rellena la columna nueva, que la versión anterior no lee.
UPDATE oauth_org_apps x SET scopes = a.scopes FROM oauth_apps a WHERE a.id = x.app_id;
SELECT jighub_rls_aplicar('app_installations', NULL, NULL, 'compartida');

-- Cambiar lo que se publica saca la ficha del directorio hasta nuevo visto bueno.
-- +goose StatementBegin
CREATE FUNCTION jighub_ficha_cambiada() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF (NEW.summary, NEW.details, NEW.category, NEW.help_url, NEW.privacy_url, NEW.reasons)
        IS DISTINCT FROM (OLD.summary, OLD.details, OLD.category, OLD.help_url, OLD.privacy_url, OLD.reasons) THEN
        NEW.revision := OLD.revision + 1;
        IF OLD.status = 'aprobada' AND NEW.status = 'aprobada' THEN
            NEW.status := 'pendiente';
            NEW.submitted_at := now();
        END IF;
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER app_listings_cambiada BEFORE UPDATE ON app_listings FOR EACH ROW EXECUTE FUNCTION jighub_ficha_cambiada();

-- +goose StatementBegin
CREATE FUNCTION jighub_ficha_marcar(app uuid) RETURNS void LANGUAGE sql AS $$
    UPDATE app_listings SET revision = revision + 1,
        status = CASE WHEN status = 'aprobada' THEN 'pendiente' ELSE status END,
        submitted_at = CASE WHEN status = 'aprobada' THEN now() ELSE submitted_at END
    WHERE app_id = app
$$;
-- +goose StatementEnd

-- El logo que solo se recodifica (logo_clean pasa de falso a verdadero sobre un logo que ya estaba) no cuenta.
-- +goose StatementBegin
CREATE FUNCTION jighub_ficha_app_cambiada() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF (NEW.name, NEW.description, NEW.homepage_url, NEW.redirect_uris, NEW.scopes)
            IS DISTINCT FROM (OLD.name, OLD.description, OLD.homepage_url, OLD.redirect_uris, OLD.scopes)
        OR (NEW.logo IS DISTINCT FROM OLD.logo AND (OLD.logo_clean OR OLD.logo IS NULL)) THEN
        PERFORM jighub_ficha_marcar(NEW.id);
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER oauth_apps_ficha AFTER UPDATE ON oauth_apps FOR EACH ROW EXECUTE FUNCTION jighub_ficha_app_cambiada();

-- +goose StatementBegin
CREATE FUNCTION jighub_ficha_captura_cambiada() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        PERFORM jighub_ficha_marcar(OLD.app_id);
        RETURN OLD;
    END IF;
    PERFORM jighub_ficha_marcar(NEW.app_id);
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER app_screenshots_ficha AFTER INSERT OR UPDATE OR DELETE ON app_screenshots FOR EACH ROW EXECUTE FUNCTION jighub_ficha_captura_cambiada();

-- +goose Down
ALTER TABLE oauth_org_apps DROP COLUMN scopes;
DROP TRIGGER oauth_apps_ficha ON oauth_apps;
SELECT jighub_rls_quitar('app_installations');
DROP TABLE app_installations;
DROP TABLE app_withdrawals;
DROP TABLE app_screenshots;
DROP TABLE app_listings;
DROP FUNCTION jighub_ficha_captura_cambiada();
DROP FUNCTION jighub_ficha_app_cambiada();
DROP FUNCTION jighub_ficha_marcar(uuid);
DROP FUNCTION jighub_ficha_cambiada();
