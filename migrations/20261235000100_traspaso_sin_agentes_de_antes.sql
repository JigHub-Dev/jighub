-- Al traspasar un proyecto, los agentes de la organización de origen pierden el acceso, pero seguían asignados a lo abierto: la
-- cola no da a otro un issue con un asignado distinto, así que se quedaba parado hasta que una persona lo quitara. Se les
-- quita de lo que está abierto (issues y propuestas, con su entrada en la línea de tiempo) y se retira lo que se les pidió
-- revisar. Lo cerrado queda como historia, y las personas asignadas no se tocan (docs/diseno/traspaso-de-proyecto.md).
-- jighub:compatible: un disparador que borra o cierra filas como lo haría quitar la asignación a mano; la versión anterior
-- escribe y lee lo mismo.
-- +goose Up
-- +goose StatementBegin
CREATE FUNCTION jighub_soltar_agentes_al_traspasar() RETURNS trigger LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
BEGIN
    WITH fuera AS (
        DELETE FROM issue_assignees a USING issues i, users u
        WHERE i.id = a.issue_id AND i.project_id = NEW.id AND i.state = 'open'
          AND u.id = a.user_id AND u.kind = 'agent' AND u.responsible_org_id = OLD.org_id
        RETURNING i.id, i.number, a.name
    ), tocados AS (
        UPDATE issues SET updated_at = now() WHERE id IN (SELECT id FROM fuera)
    )
    INSERT INTO conv_events (project_id, subject_kind, subject_key, kind, actor_kind, actor_name, data)
    SELECT NEW.id, 'issue', f.number::text, 'unassigned', 'system', 'jighub', jsonb_build_object('who', f.name) FROM fuera f;

    WITH fuera AS (
        DELETE FROM proposal_assignees a USING proposals p, users u
        WHERE p.project_id = a.project_id AND p.number = a.number AND a.project_id = NEW.id AND p.state = 'open'
          AND u.id = a.user_id AND u.kind = 'agent' AND u.responsible_org_id = OLD.org_id
        RETURNING a.number, a.name
    )
    INSERT INTO conv_events (project_id, subject_kind, subject_key, kind, actor_kind, actor_name, data)
    SELECT NEW.id, 'proposal', f.number::text, 'unassigned', 'system', 'jighub', jsonb_build_object('who', f.name) FROM fuera f;

    DELETE FROM proposal_review_requests r USING proposals p, users u
    WHERE p.project_id = r.project_id AND p.number = r.number AND r.project_id = NEW.id AND p.state = 'open'
      AND u.id = r.user_id AND u.kind = 'agent' AND u.responsible_org_id = OLD.org_id;

    UPDATE review_requests SET state = 'withdrawn', closed_at = now(), closed_by = 'jighub'
    WHERE project_id = NEW.id AND state = 'pending'
      AND requested_user_id IN (SELECT id FROM users WHERE kind = 'agent' AND responsible_org_id = OLD.org_id);
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- jighub:compatible: solo actúa al cambiar un proyecto de organización.
CREATE TRIGGER jighub_soltar_agentes_al_traspasar AFTER UPDATE OF org_id ON projects
    FOR EACH ROW WHEN (OLD.org_id IS DISTINCT FROM NEW.org_id) EXECUTE FUNCTION jighub_soltar_agentes_al_traspasar();

-- +goose Down
DROP TRIGGER jighub_soltar_agentes_al_traspasar ON projects;
DROP FUNCTION jighub_soltar_agentes_al_traspasar();
