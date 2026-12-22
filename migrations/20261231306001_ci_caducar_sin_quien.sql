-- +goose Up
-- Las políticas de CI de antes de que se comprobara quién responde por ellas no reciben plazo si esa persona ya estaba fuera:
-- caducan y alguien con permiso tiene que confirmarlas. «Fuera»: sin creadora, desactivada, sin el rol que hoy hace falta para
-- crearla (dueña para las de organización; mantenedora del proyecto para las de proyecto), o con el responsable del agente
-- desactivado.
SELECT set_config('jighub.bypass', 'on', true);
UPDATE trust_policies p SET expires_at = now(), updated_at = now()
WHERE p.expires_at > now() AND (
    NOT EXISTS (SELECT 1 FROM users u WHERE u.id = p.created_by AND u.disabled_at IS NULL AND (
        u.is_instance_admin
        OR EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = p.org_id AND m.user_id = u.id
                   AND (m.role = 'owner' OR m.role = 'maintainer' AND p.project_id IS NOT NULL))
        OR EXISTS (SELECT 1 FROM project_roles r WHERE r.project_id = p.project_id AND r.role IN ('maintainer', 'owner')
                   AND (r.user_id = u.id OR r.team_id IN (SELECT t.team_id FROM team_members t WHERE t.user_id = u.id)))))
    OR EXISTS (SELECT 1 FROM users a LEFT JOIN users s ON s.id = a.responsible_user_id
               WHERE a.id = p.agent_id AND (a.disabled_at IS NOT NULL OR s.disabled_at IS NOT NULL)));

-- +goose Down
SELECT 1;
