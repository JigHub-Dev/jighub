-- +goose Up
-- jighub:compatible: tabla nueva y vacía y disparadores que sin filas en renamed_names no rechazan nada.
-- Renombrar organizaciones, cuentas y proyectos (docs/diseno/renombrar.md). Los nombres de antes de organizaciones y cuentas
-- quedan reservados aquí para siempre (`subject` es la organización o la cuenta, sin clave ajena: la reserva sigue aunque se
-- borre). Los de proyecto se reservan en project_redirects, como los del traspaso; aquí solo se anotan para el freno.
CREATE TABLE renamed_names (
    id         bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    kind       text        NOT NULL CHECK (kind IN ('org', 'user', 'project')),
    slug       text        NOT NULL, -- el nombre de antes
    subject    uuid        NOT NULL,
    renamed_by uuid        REFERENCES users (id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX renamed_names_slug_idx ON renamed_names (slug) WHERE kind <> 'project';
CREATE INDEX renamed_names_esqueleto_idx ON renamed_names (jighub_esqueleto(slug)) WHERE kind <> 'project';
CREATE INDEX renamed_names_subject_idx ON renamed_names (kind, subject, created_at);

-- Nadie ocupa el nombre de antes, ni uno que se le parezca. Organizaciones y cuentas comparten las reservas.
-- +goose StatementBegin
CREATE FUNCTION jighub_nombre_de_organizacion_reservado() RETURNS trigger LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
BEGIN
    IF TG_OP = 'UPDATE' AND NEW.slug = OLD.slug THEN
        RETURN NEW;
    END IF;
    -- Un alta que choca con una fila que ya está (ON CONFLICT) no crea nada.
    IF TG_OP = 'INSERT' AND EXISTS (SELECT 1 FROM organizations WHERE slug = NEW.slug) THEN
        RETURN NEW;
    END IF;
    -- Vuelve la misma organización, o es el espacio personal de la cuenta que ya recuperó ese nombre.
    IF EXISTS (SELECT 1 FROM renamed_names r WHERE r.kind <> 'project' AND jighub_esqueleto(r.slug) = jighub_esqueleto(NEW.slug)
               AND NOT (r.kind = 'org' AND r.subject = NEW.id)
               AND NOT (r.kind = 'user' AND EXISTS (SELECT 1 FROM users u WHERE u.id = r.subject AND u.handle = NEW.slug))) THEN
        RAISE EXCEPTION 'ese nombre está reservado' USING ERRCODE = 'unique_violation', CONSTRAINT = 'jighub_nombre_reservado';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION jighub_nombre_de_cuenta_reservado() RETURNS trigger LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
BEGIN
    IF TG_OP = 'UPDATE' AND NEW.handle = OLD.handle THEN
        RETURN NEW;
    END IF;
    IF TG_OP = 'INSERT' AND EXISTS (SELECT 1 FROM users WHERE handle = NEW.handle) THEN
        RETURN NEW;
    END IF;
    IF EXISTS (SELECT 1 FROM renamed_names r WHERE r.kind <> 'project' AND jighub_esqueleto(r.slug) = jighub_esqueleto(NEW.handle)
               AND NOT (r.kind = 'user' AND r.subject = NEW.id)) THEN
        RAISE EXCEPTION 'ese nombre está reservado' USING ERRCODE = 'unique_violation', CONSTRAINT = 'jighub_nombre_reservado';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd

-- jighub:compatible: sin filas en renamed_names no rechaza nada de lo que escribe la versión anterior
CREATE TRIGGER jighub_nombre_reservado BEFORE INSERT OR UPDATE OF slug ON organizations
    FOR EACH ROW EXECUTE FUNCTION jighub_nombre_de_organizacion_reservado();
-- jighub:compatible: igual que el de organizations
CREATE TRIGGER jighub_nombre_reservado BEFORE INSERT OR UPDATE OF handle ON users
    FOR EACH ROW EXECUTE FUNCTION jighub_nombre_de_cuenta_reservado();

-- +goose Down
DROP TRIGGER jighub_nombre_reservado ON users;
DROP TRIGGER jighub_nombre_reservado ON organizations;
DROP FUNCTION jighub_nombre_de_cuenta_reservado();
DROP FUNCTION jighub_nombre_de_organizacion_reservado();
DROP TABLE renamed_names;
