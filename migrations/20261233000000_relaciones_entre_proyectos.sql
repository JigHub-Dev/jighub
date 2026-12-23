-- +goose Up
-- jighub:compatible: tabla nueva y vacía, y disparadores que sin filas en ella no rechazan ni borran nada.
-- Relaciones entre issues de PROYECTOS DISTINTOS de la misma organización (docs/ISSUES.md, «Relaciones entre proyectos»). Van en
-- tabla aparte, y no en issue_blocks ni issue_parents, a propósito: nada de lo que ya cuenta o lista relaciones de un proyecto
-- puede enseñar por descuido algo de otro que quien mira no lee. Quien las enseña filtra por lo que puede leer.
CREATE TABLE issue_cross_links (
    kind       text NOT NULL CHECK (kind IN ('blocks', 'parent')),
    from_id    uuid NOT NULL REFERENCES issues (id) ON DELETE CASCADE, -- el que bloquea, o el padre
    to_id      uuid NOT NULL REFERENCES issues (id) ON DELETE CASCADE, -- el bloqueado, o el hijo
    created_by text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (kind, from_id, to_id),
    CONSTRAINT issue_cross_links_not_self CHECK (from_id <> to_id)
);
CREATE INDEX issue_cross_links_from_idx ON issue_cross_links (from_id);
CREATE INDEX issue_cross_links_to_idx ON issue_cross_links (to_id);
CREATE UNIQUE INDEX issue_cross_links_one_parent ON issue_cross_links (to_id) WHERE kind = 'parent';
SELECT jighub_rls_aplicar('issue_cross_links', 'from_id', 'issues', 'estricta');

-- La regla en la base: dos proyectos distintos de una sola organización. Entre organizaciones solo se cita.
-- +goose StatementBegin
CREATE FUNCTION jighub_relacion_entre_proyectos() RETURNS trigger LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
DECLARE
    orgs integer;
    proyectos integer;
BEGIN
    SELECT count(DISTINCT p.org_id), count(DISTINCT p.id) INTO orgs, proyectos
    FROM issues i JOIN projects p ON p.id = i.project_id WHERE i.id IN (NEW.from_id, NEW.to_id);
    IF orgs <> 1 OR proyectos <> 2 THEN
        RAISE EXCEPTION 'jighub: solo se relacionan issues de dos proyectos de la misma organización' USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER jighub_relacion_entre_proyectos BEFORE INSERT OR UPDATE OF from_id, to_id ON issue_cross_links
    FOR EACH ROW EXECUTE FUNCTION jighub_relacion_entre_proyectos();

-- Traspasar un proyecto a otra organización suelta sus relaciones con otros: no queda ninguna cruzando organizaciones.
-- +goose StatementBegin
CREATE FUNCTION jighub_soltar_relaciones_al_traspasar() RETURNS trigger LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
BEGIN
    DELETE FROM issue_cross_links x USING issues i
    WHERE i.project_id = NEW.id AND (x.from_id = i.id OR x.to_id = i.id);
    RETURN NULL;
END $$;
-- +goose StatementEnd
-- jighub:compatible: solo borra filas de la tabla nueva; la versión anterior no las escribe ni las lee
CREATE TRIGGER jighub_soltar_relaciones_al_traspasar AFTER UPDATE OF org_id ON projects
    FOR EACH ROW WHEN (OLD.org_id IS DISTINCT FROM NEW.org_id) EXECUTE FUNCTION jighub_soltar_relaciones_al_traspasar();

-- +goose Down
DROP TRIGGER jighub_soltar_relaciones_al_traspasar ON projects;
DROP FUNCTION jighub_soltar_relaciones_al_traspasar();
SELECT jighub_rls_quitar('issue_cross_links');
DROP TABLE issue_cross_links;
DROP FUNCTION jighub_relacion_entre_proyectos();
