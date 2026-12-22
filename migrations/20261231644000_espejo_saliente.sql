-- +goose Up
-- Espejo saliente (docs/diseno/ESPEJO-SALIENTE.md): cada @N del tronco principal se envía a un repositorio git de fuera. Un destino
-- por proyecto. El token con permiso de escritura se guarda cifrado (la misma caja que las importaciones) y nunca vuelve a la página;
-- por ssh se usa la llave de despliegue del proyecto. Todo se añade: la versión anterior sigue funcionando.
CREATE TABLE project_push_mirrors (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id        uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    project_id    uuid NOT NULL UNIQUE REFERENCES projects (id) ON DELETE CASCADE,
    url           text NOT NULL CHECK (char_length(url) <= 1000),
    branch        text NOT NULL CHECK (char_length(branch) <= 100),
    token_sealed  bytea,
    status        text NOT NULL DEFAULT 'activo' CHECK (status IN ('activo', 'pausado')),
    pause_reason  text NOT NULL DEFAULT '',
    error         text NOT NULL DEFAULT '',
    last_tx       bigint NOT NULL DEFAULT 0,
    last_head     text NOT NULL DEFAULT '',
    last_sent_at  timestamptz,
    failures      integer NOT NULL DEFAULT 0,
    next_run_at   timestamptz NOT NULL DEFAULT now(),
    running_since timestamptz,
    created_by    uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX project_push_mirrors_due_idx ON project_push_mirrors (next_run_at) WHERE status = 'activo';

SELECT jighub_rls_aplicar('project_push_mirrors', NULL, NULL, 'estricta');

-- Regla de organización: nada de sus proyectos se envía fuera. Va en organizations porque org_rules nace en una migración posterior.
ALTER TABLE organizations ADD COLUMN forbid_push_mirror boolean NOT NULL DEFAULT false;

-- Al traspasar un proyecto, el destino y su token se borran: eran de la dueña de antes (al borrarlo, la clave ajena ya lo hace).
-- +goose StatementBegin
CREATE FUNCTION jighub_borra_envio_al_traspasar() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM project_push_mirrors WHERE project_id = NEW.id;
    RETURN NULL;
END $$;
-- +goose StatementEnd
-- jighub:compatible: solo toca una tabla nueva que la versión anterior no conoce.
CREATE TRIGGER jighub_borra_envio_al_traspasar AFTER UPDATE OF org_id ON projects FOR EACH ROW
    WHEN (OLD.org_id IS DISTINCT FROM NEW.org_id)
    EXECUTE FUNCTION jighub_borra_envio_al_traspasar();

-- Un proyecto que deja de estar enlazado con su proyecto de jig no envía nada: ese nombre puede ser ahora el código de otro.
-- +goose StatementBegin
CREATE FUNCTION jighub_pausa_envio_sin_jig() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE project_push_mirrors SET status = 'pausado', pause_reason = 'enlace', running_since = NULL, updated_at = now(),
        error = 'El proyecto dejó de estar enlazado con su proyecto de jig. No se reanuda solo.'
    WHERE project_id = NEW.id AND status <> 'pausado';
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- jighub:compatible: solo toca una tabla nueva que la versión anterior no conoce.
CREATE TRIGGER jighub_pausa_envio_sin_jig AFTER UPDATE ON projects FOR EACH ROW
    WHEN ((OLD.jigd_unlinked_name IS NULL AND NEW.jigd_unlinked_name IS NOT NULL)
        OR (OLD.jigd_doubt_ms IS NULL AND NEW.jigd_doubt_ms IS NOT NULL))
    EXECUTE FUNCTION jighub_pausa_envio_sin_jig();

-- +goose Down
DROP TRIGGER jighub_borra_envio_al_traspasar ON projects;
DROP FUNCTION jighub_borra_envio_al_traspasar();
ALTER TABLE organizations DROP COLUMN forbid_push_mirror;
DROP TRIGGER jighub_pausa_envio_sin_jig ON projects;
DROP FUNCTION jighub_pausa_envio_sin_jig();
SELECT jighub_rls_quitar('project_push_mirrors');
DROP TABLE project_push_mirrors;
