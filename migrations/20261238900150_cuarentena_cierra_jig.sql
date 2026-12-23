-- +goose Up
-- Entrar o salir de la cuarentena no cambia la visibilidad, así que `jighub_apunta_cierre` no lo veía y jig seguía público. Se
-- apunta en la misma transacción: jighub lo lleva a jig en segundos, en los dos sentidos, y reintenta si jig no contesta.
-- +goose StatementBegin
CREATE FUNCTION jighub_apunta_cuarentena() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path FROM CURRENT AS $$
BEGIN
    -- Al apartar un público es un cierre (sale de los tokens); al soltar, o si no era público, solo se comprueba.
    INSERT INTO jig_pending_closes (jigd_project, confirm_only)
    VALUES (NEW.jigd_project, NEW.quarantined_at IS NULL OR NEW.visibility <> 'public')
    ON CONFLICT (jigd_project) DO UPDATE
        SET confirm_only = jig_pending_closes.confirm_only AND EXCLUDED.confirm_only, version = EXCLUDED.version;
    RETURN NULL;
END $$;
-- +goose StatementEnd
-- jighub:compatible: no rechaza ni cambia ninguna escritura; solo apunta en una tabla que la versión anterior ya lee
CREATE TRIGGER jighub_apunta_cuarentena AFTER UPDATE ON projects FOR EACH ROW
    WHEN ((OLD.quarantined_at IS NULL) <> (NEW.quarantined_at IS NULL)) EXECUTE FUNCTION jighub_apunta_cuarentena();

-- Lo que ya estaba apartado y público se cierra al arrancar.
INSERT INTO jig_pending_closes (jigd_project)
SELECT DISTINCT jigd_project FROM projects WHERE quarantined_at IS NOT NULL AND visibility = 'public'
ON CONFLICT (jigd_project) DO UPDATE SET confirm_only = false, version = EXCLUDED.version;

-- +goose Down
DROP TRIGGER jighub_apunta_cuarentena ON projects;
DROP FUNCTION jighub_apunta_cuarentena();
