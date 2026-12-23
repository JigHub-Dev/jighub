-- +goose Up
-- Ocultar un ofrecimiento de ayuda desde la moderación, con el mismo mecanismo de retiradas y apelación
-- (20261236700000): nada se borra, quien lo escribió lo ve con el motivo y puede apelar una vez.
ALTER TABLE help_offers ADD COLUMN hidden_at timestamptz;
ALTER TABLE help_offers ADD COLUMN hidden_by uuid; -- sin clave ajena, como takedowns.by_id

-- jighub:compatible: solo amplía los valores admitidos
ALTER TABLE takedowns DROP CONSTRAINT takedowns_kind_check;
-- jighub:compatible: solo amplía los valores admitidos
ALTER TABLE takedowns ADD CONSTRAINT takedowns_kind_check CHECK (kind IN ('comment', 'discussion', 'wiki-image', 'snippet', 'snippet-comment', 'project', 'project-text', 'profile', 'org-design', 'org-page', 'list', 'collection', 'help-offer')) NOT VALID;
ALTER TABLE takedowns VALIDATE CONSTRAINT takedowns_kind_check;

-- La misma función de 20261236700000, con los ofrecimientos en el aviso y en el motivo del reporte.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_retirada(p_kind text, p_ref text, p_author uuid, p_org uuid, p_project uuid, p_reason text, p_by uuid) RETURNS void LANGUAGE plpgsql AS $$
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
    IF v_reason IN ('', 'fuera-de-tema') AND p_kind IN ('comment', 'discussion', 'wiki-image', 'snippet', 'snippet-comment', 'help-offer') THEN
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
            WHEN 'help-offer' THEN 'Se ocultó tu ofrecimiento de ayuda'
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

-- +goose StatementBegin
CREATE FUNCTION jighub_retirada_de_ofrecimiento() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.hidden_at IS NOT NULL THEN
        PERFORM jighub_retirada('help-offer', NEW.id::text, NEW.user_id, NULL, NEW.project_id, '', NEW.hidden_by);
    ELSE
        PERFORM jighub_retirada_levantada('help-offer', NEW.id::text);
    END IF;
    RETURN NULL;
END $$;
-- +goose StatementEnd
-- jighub:compatible: el disparador solo escribe en takedowns y en notifications
CREATE TRIGGER retirada_de_ofrecimiento AFTER UPDATE OF hidden_at ON help_offers FOR EACH ROW WHEN ((OLD.hidden_at IS NULL) <> (NEW.hidden_at IS NULL))
    EXECUTE FUNCTION jighub_retirada_de_ofrecimiento();

-- +goose Down
DROP TRIGGER retirada_de_ofrecimiento ON help_offers;
DROP FUNCTION jighub_retirada_de_ofrecimiento();
DELETE FROM takedowns WHERE kind = 'help-offer';
ALTER TABLE takedowns DROP CONSTRAINT takedowns_kind_check;
ALTER TABLE takedowns ADD CONSTRAINT takedowns_kind_check CHECK (kind IN ('comment', 'discussion', 'wiki-image', 'snippet', 'snippet-comment', 'project', 'project-text', 'profile', 'org-design', 'org-page', 'list', 'collection'));
ALTER TABLE help_offers DROP COLUMN hidden_by;
ALTER TABLE help_offers DROP COLUMN hidden_at;
