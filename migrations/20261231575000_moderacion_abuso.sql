-- +goose Up
-- Abuso y moderación: reportes que van a quien administra la instalación, motivos y tipos nuevos, y las acciones reversibles
-- de la cola (ocultar un proyecto, vaciar un perfil). Todo se añade: la versión anterior sigue funcionando.

-- escalated: la denunciada modera el proyecto; el reporte solo lo ve quien administra la instalación.
ALTER TABLE reports ADD COLUMN escalated boolean NOT NULL DEFAULT false;

-- jighub:compatible: solo amplía los valores admitidos
ALTER TABLE reports DROP CONSTRAINT reports_target_kind_check;
-- jighub:compatible: solo amplía los valores admitidos
ALTER TABLE reports ADD CONSTRAINT reports_target_kind_check CHECK (target_kind IN ('user', 'project', 'discussion', 'comment', 'issue', 'proposal', 'org', 'app', 'attachment', 'url')) NOT VALID;
ALTER TABLE reports VALIDATE CONSTRAINT reports_target_kind_check;
-- jighub:compatible: solo amplía los valores admitidos
ALTER TABLE reports DROP CONSTRAINT reports_reason_check;
-- jighub:compatible: solo amplía los valores admitidos
ALTER TABLE reports ADD CONSTRAINT reports_reason_check CHECK (reason IN ('spam', 'abuso', 'seguridad', 'derechos', 'suplantacion', 'phishing', 'otro')) NOT VALID;
ALTER TABLE reports VALIDATE CONSTRAINT reports_reason_check;

-- Una acción vigente (undone_at nulo) oculta un proyecto o mantiene vacío un perfil. saved es lo que había, para devolverlo.
CREATE TABLE moderation_actions (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id uuid REFERENCES projects (id) ON DELETE CASCADE,
    user_id    uuid REFERENCES users (id) ON DELETE CASCADE,
    reason     text NOT NULL CHECK (char_length(reason) BETWEEN 1 AND 1000),
    saved      jsonb NOT NULL DEFAULT '{}',
    by_id      uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    undone_at  timestamptz,
    undone_by  uuid REFERENCES users (id) ON DELETE SET NULL,
    CONSTRAINT moderation_actions_target CHECK (num_nonnulls(project_id, user_id) = 1)
);
CREATE UNIQUE INDEX moderation_actions_project_idx ON moderation_actions (project_id) WHERE undone_at IS NULL;
CREATE UNIQUE INDEX moderation_actions_user_idx ON moderation_actions (user_id) WHERE undone_at IS NULL;

-- Un perfil vaciado no se vuelve a llenar por ninguna vía (ajustes, API, SCIM) mientras la acción siga vigente.
-- +goose StatementBegin
CREATE FUNCTION jighub_perfil_vaciado(u uuid) RETURNS boolean LANGUAGE sql STABLE AS $$
    SELECT EXISTS (SELECT 1 FROM moderation_actions WHERE user_id = u AND undone_at IS NULL)
$$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION jighub_perfil_vaciado_usuario() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    -- Al borrar la cuenta se va también lo guardado, que son datos suyos.
    IF NEW.deleted_at IS NOT NULL AND OLD.deleted_at IS NULL THEN
        DELETE FROM moderation_actions WHERE user_id = NEW.id;
        RETURN NEW;
    END IF;
    IF jighub_perfil_vaciado(NEW.id) THEN
        NEW.display_name := NEW.handle;
        NEW.bio := '';
        NEW.company := '';
        NEW.location := '';
        NEW.website := '';
        NEW.avatar_url := '';
        NEW.profile_readme := '';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER users_perfil_vaciado BEFORE UPDATE ON users FOR EACH ROW EXECUTE FUNCTION jighub_perfil_vaciado_usuario();
-- +goose StatementBegin
CREATE FUNCTION jighub_perfil_vaciado_fila() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF jighub_perfil_vaciado(NEW.user_id) THEN
        RETURN NULL;
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER avatars_perfil_vaciado BEFORE INSERT ON avatars FOR EACH ROW EXECUTE FUNCTION jighub_perfil_vaciado_fila();
CREATE TRIGGER profile_links_perfil_vaciado BEFORE INSERT ON profile_links FOR EACH ROW EXECUTE FUNCTION jighub_perfil_vaciado_fila();
CREATE TRIGGER profile_status_perfil_vaciado BEFORE INSERT ON profile_status FOR EACH ROW EXECUTE FUNCTION jighub_perfil_vaciado_fila();
-- +goose StatementBegin
CREATE FUNCTION jighub_perfil_vaciado_diseno() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF jighub_perfil_vaciado(NEW.user_id) THEN
        NEW.published := NULL;
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER profile_designs_perfil_vaciado BEFORE INSERT OR UPDATE ON profile_designs FOR EACH ROW EXECUTE FUNCTION jighub_perfil_vaciado_diseno();

-- +goose StatementBegin
CREATE FUNCTION jighub_perfil_vaciado_imagen() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF jighub_perfil_vaciado(NEW.user_id) THEN
        NEW.public := false;
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER profile_design_images_perfil_vaciado BEFORE INSERT OR UPDATE ON profile_design_images FOR EACH ROW EXECUTE FUNCTION jighub_perfil_vaciado_imagen();

-- +goose Down
DROP TRIGGER profile_design_images_perfil_vaciado ON profile_design_images;
DROP FUNCTION jighub_perfil_vaciado_imagen();
DROP TRIGGER profile_designs_perfil_vaciado ON profile_designs;
DROP TRIGGER profile_status_perfil_vaciado ON profile_status;
DROP TRIGGER profile_links_perfil_vaciado ON profile_links;
DROP TRIGGER avatars_perfil_vaciado ON avatars;
DROP TRIGGER users_perfil_vaciado ON users;
DROP FUNCTION jighub_perfil_vaciado_diseno();
DROP FUNCTION jighub_perfil_vaciado_fila();
DROP FUNCTION jighub_perfil_vaciado_usuario();
DROP FUNCTION jighub_perfil_vaciado(uuid);
DROP TABLE moderation_actions;
DELETE FROM reports WHERE target_kind NOT IN ('user', 'project', 'discussion', 'comment') OR reason IN ('suplantacion', 'phishing');
ALTER TABLE reports DROP CONSTRAINT reports_reason_check;
ALTER TABLE reports ADD CONSTRAINT reports_reason_check CHECK (reason IN ('spam', 'abuso', 'seguridad', 'derechos', 'otro'));
ALTER TABLE reports DROP CONSTRAINT reports_target_kind_check;
ALTER TABLE reports ADD CONSTRAINT reports_target_kind_check CHECK (target_kind IN ('user', 'project', 'discussion', 'comment'));
ALTER TABLE reports DROP COLUMN escalated;
