-- +goose Up
-- jighub:compatible: tabla nueva y vacía; el tipo de aviso se añade a los que ya se admiten.
-- El padre de OTRO proyecto que un issue tenía y fue sustituido. Va en tabla aparte, y no en la línea de tiempo (conv_events),
-- porque solo lo puede ver quien lee el proyecto de aquel padre: ni recuentos, ni exportación, ni eventos lo delatan.
CREATE TABLE issue_parent_history (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    child_id    uuid NOT NULL REFERENCES issues (id) ON DELETE CASCADE,
    parent_id   uuid NOT NULL REFERENCES issues (id) ON DELETE CASCADE, -- el que dejó de ser su padre
    actor_kind  text NOT NULL,
    actor_name  text NOT NULL,
    replaced_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX issue_parent_history_child_idx ON issue_parent_history (child_id);
CREATE INDEX issue_parent_history_parent_idx ON issue_parent_history (parent_id);
SELECT jighub_rls_aplicar('issue_parent_history', 'child_id', 'issues', 'estricta');

-- Traspasar un proyecto a otra organización borra la historia que lo une a otros.
-- +goose StatementBegin
CREATE FUNCTION jighub_soltar_historia_de_padres_al_traspasar() RETURNS trigger LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
BEGIN
    DELETE FROM issue_parent_history h USING issues c, issues a
    WHERE c.id = h.child_id AND a.id = h.parent_id AND c.project_id <> a.project_id AND NEW.id IN (c.project_id, a.project_id);
    RETURN NULL;
END $$;
-- +goose StatementEnd
-- jighub:compatible: solo borra filas de la tabla nueva; la versión anterior no las escribe ni las lee
CREATE TRIGGER jighub_soltar_historia_de_padres_al_traspasar AFTER UPDATE OF org_id ON projects
    FOR EACH ROW WHEN (OLD.org_id IS DISTINCT FROM NEW.org_id) EXECUTE FUNCTION jighub_soltar_historia_de_padres_al_traspasar();

-- jighub:compatible: solo admite más valores.
ALTER TABLE conv_notices DROP CONSTRAINT conv_notices_kind_check;
-- jighub:compatible: solo admite más valores; todo lo que la versión anterior escribe sigue entrando.
ALTER TABLE conv_notices ADD CONSTRAINT conv_notices_kind_check
    CHECK (kind IN ('mention', 'reply', 'ref', 'review', 'assigned', 'closed', 'reopened', 'unblocked',
                    'review_request', 'review_ok', 'purge_request', 'purge_confirm', 'stale', 'follow_comment', 'follow_version', 'follow_merged',
                    'follow_closed', 'follow_approved', 'follow_changes', 'follow_discussion', 'subs_done', 'answer_accepted', 'announcement',
                    'sub_replaced'));

-- +goose Down
DELETE FROM conv_notices WHERE kind = 'sub_replaced';
ALTER TABLE conv_notices DROP CONSTRAINT conv_notices_kind_check;
ALTER TABLE conv_notices ADD CONSTRAINT conv_notices_kind_check
    CHECK (kind IN ('mention', 'reply', 'ref', 'review', 'assigned', 'closed', 'reopened', 'unblocked',
                    'review_request', 'review_ok', 'purge_request', 'purge_confirm', 'stale', 'follow_comment', 'follow_version', 'follow_merged',
                    'follow_closed', 'follow_approved', 'follow_changes', 'follow_discussion', 'subs_done', 'answer_accepted', 'announcement'));
DROP TRIGGER jighub_soltar_historia_de_padres_al_traspasar ON projects;
DROP FUNCTION jighub_soltar_historia_de_padres_al_traspasar();
SELECT jighub_rls_quitar('issue_parent_history');
DROP TABLE issue_parent_history;
