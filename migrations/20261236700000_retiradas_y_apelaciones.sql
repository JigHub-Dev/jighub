-- +goose Up
-- Lo que se oculta o se retira de una cuenta: para que su autora lo vea con el motivo, pueda apelar una vez y sepa en qué
-- quedó (internal/community/retiradas.go). Las filas las ponen y las cierran los disparadores de abajo, así que ninguna vía de
-- ocultar se queda fuera. Lo que ya estaba oculto antes de esta migración no se apunta.
CREATE TABLE takedowns (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id         uuid REFERENCES users (id) ON DELETE CASCADE,         -- la persona que responde de lo retirado
    organization_id uuid REFERENCES organizations (id) ON DELETE CASCADE, -- o la organización, si es de ella
    author_id       uuid REFERENCES users (id) ON DELETE CASCADE,         -- la cuenta que lo escribió (puede ser un agente)
    project_id      uuid REFERENCES projects (id) ON DELETE CASCADE,
    kind            text NOT NULL CHECK (kind IN ('comment', 'discussion', 'wiki-image', 'snippet', 'snippet-comment', 'project', 'project-text', 'profile', 'org-design', 'org-page', 'list', 'collection')),
    ref             text NOT NULL, -- el id de lo oculto o, en las acciones de la instalación, el de la acción
    reason          text NOT NULL DEFAULT '',
    by_id           uuid,          -- sin clave ajena: solo sirve para que decida otra persona; nunca se enseña
    created_at      timestamptz NOT NULL DEFAULT now(),
    restored_at     timestamptz,
    appeal          text NOT NULL DEFAULT '' CHECK (char_length(appeal) <= 1000),
    appealed_at     timestamptz,
    appealed_by     uuid,
    outcome        text NOT NULL DEFAULT '' CHECK (outcome IN ('', 'mantenida', 'restaurada')),
    outcome_note    text NOT NULL DEFAULT '' CHECK (char_length(outcome_note) <= 1000),
    resolved_by     uuid,
    resolved_at     timestamptz,
    CONSTRAINT takedowns_owner CHECK (num_nonnulls(user_id, organization_id) = 1)
);
CREATE UNIQUE INDEX takedowns_live_key ON takedowns (kind, ref) WHERE restored_at IS NULL;
CREATE INDEX takedowns_user_idx ON takedowns (user_id, created_at DESC);
CREATE INDEX takedowns_author_idx ON takedowns (author_id, created_at DESC);
CREATE INDEX takedowns_org_idx ON takedowns (organization_id, created_at DESC) WHERE organization_id IS NOT NULL;
CREATE INDEX takedowns_appeal_idx ON takedowns (appealed_at) WHERE appealed_at IS NOT NULL AND outcome = '';
CREATE INDEX takedowns_project_idx ON takedowns (project_id) WHERE project_id IS NOT NULL;

-- Apunta una retirada y avisa dentro de jighub, sin correo (emailed_at ya puesto). p_org dice que lo retirado es de una
-- organización; si no, se busca quién responde de p_author: la persona o, en un agente, su responsable.
-- +goose StatementBegin
CREATE FUNCTION jighub_retirada(p_kind text, p_ref text, p_author uuid, p_org uuid, p_project uuid, p_reason text, p_by uuid) RETURNS void LANGUAGE plpgsql AS $$
DECLARE
    v_kind text;
    v_resp_user uuid;
    v_resp_org uuid;
    v_person uuid;
    v_org uuid := p_org;
    v_reason text := coalesce(p_reason, '');
    v_report text;
    v_target text;
    v_id uuid;
BEGIN
    IF v_org IS NULL THEN
        SELECT u.kind, u.responsible_user_id, u.responsible_org_id INTO v_kind, v_resp_user, v_resp_org FROM users u WHERE u.id = p_author;
        IF NOT FOUND THEN RETURN; END IF;
        IF v_kind = 'agent' AND v_resp_user IS NOT NULL THEN v_person := v_resp_user;
        ELSIF v_kind = 'agent' AND v_resp_org IS NOT NULL THEN v_org := v_resp_org;
        ELSE v_person := p_author;
        END IF;
    END IF;
    -- Lo propio que alguien oculta no es una retirada; lo de una cuenta suspendida o borrada no se le anuncia.
    IF v_person IS NOT NULL AND (v_person = p_by OR EXISTS (SELECT 1 FROM users u WHERE u.id = v_person AND (u.disabled_at IS NOT NULL OR u.deleted_at IS NOT NULL))) THEN
        RETURN;
    END IF;
    -- El motivo del reporte abierto manda cuando quien oculta no eligió uno o solo pudo poner el genérico.
    IF v_reason IN ('', 'fuera-de-tema') AND p_kind IN ('comment', 'discussion', 'wiki-image', 'snippet', 'snippet-comment') THEN
        v_target := p_ref;
        IF p_kind = 'discussion' THEN
            SELECT d.project_id::text || ':' || d.number INTO v_target FROM discussions d WHERE d.id::text = p_ref;
        END IF;
        SELECT r.reason INTO v_report FROM reports r
        WHERE r.state = 'abierto' AND r.target_kind = p_kind AND r.target_id = v_target
          AND (v_reason = '' OR r.reason IN ('seguridad', 'derechos', 'suplantacion', 'phishing'))
        ORDER BY r.created_at LIMIT 1;
        v_reason := coalesce(v_report, v_reason);
    END IF;
    INSERT INTO takedowns (user_id, organization_id, author_id, project_id, kind, ref, reason, by_id)
    VALUES (v_person, v_org, p_author, p_project, p_kind, p_ref, v_reason, p_by)
    ON CONFLICT (kind, ref) WHERE restored_at IS NULL DO NOTHING
    RETURNING id INTO v_id;
    IF v_id IS NULL THEN RETURN; END IF;
    -- Un aviso por persona y proyecto: ocultar en bloque no llena la bandeja.
    INSERT INTO notifications (user_id, project_id, kind, urgency, group_key, subject, title, body, href, emailed_at)
    SELECT u.id, p_project, 'retirada', 'inmediata', 'retirada:' || coalesce(p_project::text, 'cuenta'), 'retirada',
        CASE p_kind
            WHEN 'comment' THEN 'Se ocultó un texto tuyo'
            WHEN 'discussion' THEN 'Se ocultó una discusión tuya'
            WHEN 'wiki-image' THEN 'Se ocultó una imagen tuya de la wiki'
            WHEN 'snippet' THEN 'Se ocultó un fragmento tuyo'
            WHEN 'snippet-comment' THEN 'Se ocultó un comentario tuyo en un fragmento'
            WHEN 'project' THEN 'Se ocultó un proyecto de tu organización'
            WHEN 'project-text' THEN 'Se retiraron la descripción y los temas de un proyecto'
            WHEN 'profile' THEN 'Se retiraron los datos públicos de tu perfil'
            WHEN 'list' THEN 'Se retiraron el nombre y la descripción de una lista'
            WHEN 'collection' THEN 'Se retiraron el nombre y la descripción de una colección'
            ELSE 'Se retiró contenido de la página de tu organización'
        END,
        'Mira el motivo. Si no estás de acuerdo, puedes apelar una vez.', '/moderacion/retiradas', now()
    FROM users u
    WHERE u.kind <> 'agent' AND u.disabled_at IS NULL AND u.deleted_at IS NULL
      AND (u.id = v_person OR u.id IN (SELECT m.user_id FROM org_members m WHERE m.org_id = v_org AND m.role = 'owner' AND NOT m.unaccepted))
    ON CONFLICT (user_id, group_key) WHERE group_key <> '' AND state <> 'hecha'
    DO UPDATE SET count = notifications.count + 1, title = 'Se ocultaron o retiraron ' || (notifications.count + 1) || ' cosas tuyas',
        state = 'nueva', updated_at = now(), seen_at = NULL;
END $$;
-- +goose StatementEnd

-- Lo retirado volvió a verse: se cierra, y una apelación pendiente queda como restaurada.
-- +goose StatementBegin
CREATE FUNCTION jighub_retirada_levantada(p_kind text, p_ref text) RETURNS void LANGUAGE plpgsql AS $$
BEGIN
    UPDATE takedowns SET restored_at = now(),
        outcome = CASE WHEN appealed_at IS NOT NULL AND outcome = '' THEN 'restaurada' ELSE outcome END,
        resolved_at = CASE WHEN appealed_at IS NOT NULL AND outcome = '' THEN now() ELSE resolved_at END
    WHERE kind = p_kind AND ref = p_ref AND restored_at IS NULL;
END $$;
-- +goose StatementEnd

-- ---- comentarios, descripciones y páginas de la wiki ----
-- +goose StatementBegin
CREATE FUNCTION jighub_retirada_de_comentario() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    c record;
    v_author uuid;
BEGIN
    SELECT s.author_id, s.author_kind, s.author_name, s.role, s.subject_kind, s.subject_key, s.project_id, s.moved_to
    INTO c FROM conv_comments s WHERE s.id = NEW.comment_id;
    -- El resto que deja un traslado no es otra retirada.
    IF NOT FOUND OR c.moved_to IS NOT NULL THEN RETURN NULL; END IF;
    v_author := c.author_id;
    IF v_author IS NULL AND c.author_kind = 'agent' THEN
        SELECT u.id INTO v_author FROM users u WHERE u.handle = c.author_name AND u.kind = 'agent';
    END IF;
    IF c.role = 'description' AND c.subject_kind = 'issue' THEN
        -- La copia de una discusión oculta va con ella.
        IF EXISTS (SELECT 1 FROM discussions d WHERE d.project_id = c.project_id AND d.converted_issue::text = c.subject_key AND d.hidden) THEN
            RETURN NULL;
        END IF;
        SELECT coalesce(i.author_id, v_author) INTO v_author FROM issues i WHERE i.project_id = c.project_id AND i.number::text = c.subject_key;
    ELSIF c.role = 'description' AND c.subject_kind = 'discussion' THEN
        SELECT coalesce(d.author_id, v_author) INTO v_author FROM discussions d WHERE d.project_id = c.project_id AND d.number::text = c.subject_key;
    ELSIF v_author IS NULL AND c.subject_kind = 'wiki' THEN
        SELECT r.author_id INTO v_author FROM wiki_revisions r JOIN wiki_pages p ON p.id = r.page_id
        WHERE p.comment_id = NEW.comment_id AND r.author_id IS NOT NULL ORDER BY r.rev DESC LIMIT 1;
    END IF;
    PERFORM jighub_retirada('comment', NEW.comment_id::text, v_author, NULL, c.project_id, NEW.reason, NEW.by_id);
    RETURN NULL;
END $$;
-- +goose StatementEnd
-- jighub:compatible: el disparador solo escribe en takedowns y en notifications
CREATE TRIGGER retirada_de_comentario AFTER INSERT ON conv_moderation FOR EACH ROW WHEN (NEW.kind = 'hidden')
    EXECUTE FUNCTION jighub_retirada_de_comentario();

-- +goose StatementBegin
CREATE FUNCTION jighub_retirada_de_comentario_levantada() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    -- En el borrado en cascada de un proyecto o de un comentario no hay nada que restaurar.
    IF EXISTS (SELECT 1 FROM projects WHERE id = OLD.project_id) AND EXISTS (SELECT 1 FROM conv_comments WHERE id = OLD.comment_id) THEN
        PERFORM jighub_retirada_levantada('comment', OLD.comment_id::text);
    END IF;
    RETURN NULL;
END $$;
-- +goose StatementEnd
-- jighub:compatible: el disparador solo escribe en takedowns y en notifications
CREATE TRIGGER retirada_de_comentario_levantada AFTER DELETE ON conv_moderation FOR EACH ROW WHEN (OLD.kind = 'hidden')
    EXECUTE FUNCTION jighub_retirada_de_comentario_levantada();

-- ---- discusiones ----
-- +goose StatementBegin
CREATE FUNCTION jighub_retirada_de_discusion() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.hidden THEN
        PERFORM jighub_retirada('discussion', NEW.id::text, NEW.author_id, NULL, NEW.project_id, '', NEW.hidden_by);
    ELSE
        PERFORM jighub_retirada_levantada('discussion', NEW.id::text);
    END IF;
    RETURN NULL;
END $$;
-- +goose StatementEnd
-- jighub:compatible: el disparador solo escribe en takedowns y en notifications
CREATE TRIGGER retirada_de_discusion AFTER UPDATE OF hidden ON discussions FOR EACH ROW WHEN (OLD.hidden IS DISTINCT FROM NEW.hidden)
    EXECUTE FUNCTION jighub_retirada_de_discusion();

-- ---- imágenes de la wiki ----
-- +goose StatementBegin
CREATE FUNCTION jighub_retirada_de_imagen() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.hidden_at IS NOT NULL THEN
        PERFORM jighub_retirada('wiki-image', NEW.id::text, NEW.uploaded_by, NULL, NEW.project_id, '', NEW.hidden_by);
    ELSE
        PERFORM jighub_retirada_levantada('wiki-image', NEW.id::text);
    END IF;
    RETURN NULL;
END $$;
-- +goose StatementEnd
-- jighub:compatible: el disparador solo escribe en takedowns y en notifications
CREATE TRIGGER retirada_de_imagen AFTER UPDATE OF hidden_at ON wiki_images FOR EACH ROW WHEN ((OLD.hidden_at IS NULL) <> (NEW.hidden_at IS NULL))
    EXECUTE FUNCTION jighub_retirada_de_imagen();

-- ---- fragmentos y sus comentarios ----
-- +goose StatementBegin
CREATE FUNCTION jighub_retirada_de_fragmento() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.hidden_at IS NOT NULL THEN
        PERFORM jighub_retirada('snippet', NEW.id::text, NEW.owner_id, NULL, NULL, NEW.hidden_reason, NEW.hidden_by);
    ELSE
        PERFORM jighub_retirada_levantada('snippet', NEW.id::text);
    END IF;
    RETURN NULL;
END $$;
-- +goose StatementEnd
-- jighub:compatible: el disparador solo escribe en takedowns y en notifications
CREATE TRIGGER retirada_de_fragmento AFTER UPDATE OF hidden_at ON snippets FOR EACH ROW WHEN ((OLD.hidden_at IS NULL) <> (NEW.hidden_at IS NULL))
    EXECUTE FUNCTION jighub_retirada_de_fragmento();

-- +goose StatementBegin
CREATE FUNCTION jighub_retirada_de_comentario_de_fragmento() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.hidden_at IS NOT NULL THEN
        PERFORM jighub_retirada('snippet-comment', NEW.id::text, NEW.author_id, NULL, NULL, '', NULL);
    ELSE
        PERFORM jighub_retirada_levantada('snippet-comment', NEW.id::text);
    END IF;
    RETURN NULL;
END $$;
-- +goose StatementEnd
-- jighub:compatible: el disparador solo escribe en takedowns y en notifications
CREATE TRIGGER retirada_de_comentario_de_fragmento AFTER UPDATE OF hidden_at ON snippet_comments FOR EACH ROW WHEN ((OLD.hidden_at IS NULL) <> (NEW.hidden_at IS NULL))
    EXECUTE FUNCTION jighub_retirada_de_comentario_de_fragmento();

-- ---- lo que retira quien administra la instalación ----
-- +goose StatementBegin
CREATE FUNCTION jighub_retirada_de_la_instalacion() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    v_kind text;
    v_author uuid;
    v_org uuid;
    v_project uuid;
BEGIN
    IF NEW.project_id IS NOT NULL THEN
        v_kind := 'project';
        v_project := NEW.project_id;
        SELECT org_id INTO v_org FROM projects WHERE id = NEW.project_id;
    ELSIF NEW.text_project_id IS NOT NULL THEN
        v_kind := 'project-text';
        v_project := NEW.text_project_id;
        SELECT org_id INTO v_org FROM projects WHERE id = NEW.text_project_id;
    ELSIF NEW.user_id IS NOT NULL THEN
        v_kind := 'profile';
        v_author := NEW.user_id;
    ELSIF NEW.organization_id IS NOT NULL THEN
        v_kind := 'org-design';
        v_org := NEW.organization_id;
    ELSIF NEW.page_org_id IS NOT NULL THEN
        v_kind := 'org-page';
        v_org := NEW.page_org_id;
    ELSIF NEW.list_id IS NOT NULL THEN
        v_kind := 'list';
        SELECT user_id, org_id INTO v_author, v_org FROM project_lists WHERE id = NEW.list_id;
    ELSIF NEW.collection_id IS NOT NULL THEN
        v_kind := 'collection';
        SELECT CASE WHEN org_id IS NULL THEN created_by END, org_id INTO v_author, v_org FROM collections WHERE id = NEW.collection_id;
    ELSE
        RETURN NULL;
    END IF;
    PERFORM jighub_retirada(v_kind, NEW.id::text, v_author, v_org, v_project, NEW.reason, NEW.by_id);
    RETURN NULL;
END $$;
-- +goose StatementEnd
-- jighub:compatible: el disparador solo escribe en takedowns y en notifications
CREATE TRIGGER retirada_de_la_instalacion AFTER INSERT ON moderation_actions FOR EACH ROW
    EXECUTE FUNCTION jighub_retirada_de_la_instalacion();

-- +goose StatementBegin
CREATE FUNCTION jighub_retirada_de_la_instalacion_deshecha() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE takedowns SET restored_at = now(),
        outcome = CASE WHEN appealed_at IS NOT NULL AND outcome = '' THEN 'restaurada' ELSE outcome END,
        resolved_at = CASE WHEN appealed_at IS NOT NULL AND outcome = '' THEN now() ELSE resolved_at END
    WHERE ref = NEW.id::text AND restored_at IS NULL
      AND kind IN ('project', 'project-text', 'profile', 'org-design', 'org-page', 'list', 'collection');
    RETURN NULL;
END $$;
-- +goose StatementEnd
-- jighub:compatible: el disparador solo escribe en takedowns y en notifications
CREATE TRIGGER retirada_de_la_instalacion_deshecha AFTER UPDATE OF undone_at ON moderation_actions FOR EACH ROW
    WHEN (OLD.undone_at IS NULL AND NEW.undone_at IS NOT NULL)
    EXECUTE FUNCTION jighub_retirada_de_la_instalacion_deshecha();

-- ---- en qué quedó una apelación ----
-- +goose StatementBegin
CREATE FUNCTION jighub_apelacion_de_retirada_resuelta() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    -- Los avisos de quien tenía que revisarla ya no hacen falta.
    UPDATE notifications SET state = 'hecha', done_at = now()
    WHERE kind = 'apelacion' AND subject = 'retirada ' || NEW.id::text AND state <> 'hecha';
    INSERT INTO notifications (user_id, project_id, kind, urgency, subject, title, body, href, emailed_at)
    SELECT u.id, NEW.project_id, 'retirada-resuelta', 'inmediata', 'retirada ' || NEW.id::text,
        CASE NEW.outcome WHEN 'restaurada' THEN 'Revisamos tu apelación: se restauró' ELSE 'Revisamos tu apelación: se mantiene' END,
        NEW.outcome_note, '/moderacion/retiradas', now()
    FROM users u
    WHERE u.kind <> 'agent' AND u.disabled_at IS NULL AND u.deleted_at IS NULL
      AND (u.id = NEW.user_id OR u.id IN (SELECT m.user_id FROM org_members m WHERE m.org_id = NEW.organization_id AND m.role = 'owner' AND NOT m.unaccepted));
    RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE TRIGGER apelacion_de_retirada_resuelta AFTER UPDATE OF outcome ON takedowns FOR EACH ROW
    WHEN (OLD.outcome = '' AND NEW.outcome <> '')
    EXECUTE FUNCTION jighub_apelacion_de_retirada_resuelta();

-- ---- quien reportó se entera de que se revisó ----
-- +goose StatementBegin
CREATE FUNCTION jighub_reporte_revisado() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO notifications (user_id, kind, urgency, group_key, subject, title, body, href, emailed_at)
    SELECT u.id, 'reporte-revisado', 'inmediata', 'reporte-revisado', 'reporte', 'Revisamos algo que reportaste', 'Mira en qué quedó.', '/moderacion/mis-reportes', now()
    FROM users u
    WHERE u.id = NEW.reporter_id AND u.kind <> 'agent' AND u.disabled_at IS NULL AND u.deleted_at IS NULL
    ON CONFLICT (user_id, group_key) WHERE group_key <> '' AND state <> 'hecha'
    DO UPDATE SET count = notifications.count + 1, title = 'Revisamos ' || (notifications.count + 1) || ' cosas que reportaste',
        state = 'nueva', updated_at = now(), seen_at = NULL;
    RETURN NULL;
END $$;
-- +goose StatementEnd
-- jighub:compatible: el disparador solo escribe en notifications
CREATE TRIGGER reporte_revisado AFTER UPDATE OF state ON reports FOR EACH ROW
    WHEN (OLD.state = 'abierto' AND NEW.state <> 'abierto' AND NEW.reporter_id IS NOT NULL AND NEW.reporter_id IS DISTINCT FROM NEW.resolved_by)
    EXECUTE FUNCTION jighub_reporte_revisado();

-- +goose Down
DROP TRIGGER reporte_revisado ON reports;
DROP FUNCTION jighub_reporte_revisado();
DROP TRIGGER retirada_de_la_instalacion_deshecha ON moderation_actions;
DROP FUNCTION jighub_retirada_de_la_instalacion_deshecha();
DROP TRIGGER retirada_de_la_instalacion ON moderation_actions;
DROP FUNCTION jighub_retirada_de_la_instalacion();
DROP TRIGGER retirada_de_comentario_de_fragmento ON snippet_comments;
DROP FUNCTION jighub_retirada_de_comentario_de_fragmento();
DROP TRIGGER retirada_de_fragmento ON snippets;
DROP FUNCTION jighub_retirada_de_fragmento();
DROP TRIGGER retirada_de_imagen ON wiki_images;
DROP FUNCTION jighub_retirada_de_imagen();
DROP TRIGGER retirada_de_discusion ON discussions;
DROP FUNCTION jighub_retirada_de_discusion();
DROP TRIGGER retirada_de_comentario_levantada ON conv_moderation;
DROP FUNCTION jighub_retirada_de_comentario_levantada();
DROP TRIGGER retirada_de_comentario ON conv_moderation;
DROP FUNCTION jighub_retirada_de_comentario();
DROP TABLE takedowns;
DROP FUNCTION jighub_apelacion_de_retirada_resuelta();
DROP FUNCTION jighub_retirada_levantada(text, text);
DROP FUNCTION jighub_retirada(text, text, uuid, uuid, uuid, text, uuid);
DELETE FROM notifications WHERE kind IN ('retirada', 'retirada-resuelta', 'reporte-revisado');
