-- +goose Up
-- Equipos anidados (docs/diseno/equipos-anidados.md): un equipo puede tener un padre y hereda lo que el padre da, nunca al
-- revés. La herencia se calcula aquí y solo aquí: quien pregunta qué da un equipo o quién llega a él lee estas dos vistas.

-- jighub:compatible: columnas nuevas y vacías que la versión anterior no escribe
ALTER TABLE teams ADD COLUMN parent_team_id uuid, ADD COLUMN parent_set_at timestamptz;

-- El padre es de la misma organización; borrarlo deja a sus hijos sin padre.
-- jighub:compatible: la versión anterior no escribe el padre, así que la restricción no rechaza nada suyo
ALTER TABLE teams ADD CONSTRAINT teams_parent_fk FOREIGN KEY (parent_team_id, org_id)
    REFERENCES teams (id, org_id) ON DELETE SET NULL (parent_team_id);
CREATE INDEX teams_parent_idx ON teams (parent_team_id) WHERE parent_team_id IS NOT NULL;

-- Sin ciclos y como mucho cinco niveles. Se comprueba en la base para que valga escriba quien escriba; que dos cambios a la
-- vez no se crucen lo da el cerrojo de la organización que toman todos los que cambian equipos.
-- +goose StatementBegin
CREATE FUNCTION jighub_equipo_padre() RETURNS trigger LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
DECLARE
    sube uuid := NEW.parent_team_id;
    arriba int := 0;
    abajo int;
BEGIN
    IF TG_OP = 'UPDATE' AND NEW.parent_team_id IS NOT DISTINCT FROM OLD.parent_team_id THEN
        RETURN NEW;
    END IF;
    IF NEW.parent_team_id IS NULL THEN
        NEW.parent_set_at := NULL;
        RETURN NEW;
    END IF;
    NEW.parent_set_at := now();
    WHILE sube IS NOT NULL AND arriba <= 4 LOOP
        IF sube = NEW.id THEN
            RAISE EXCEPTION 'un equipo no puede colgar de sí mismo ni de uno de sus subequipos'
                USING ERRCODE = 'check_violation', CONSTRAINT = 'teams_parent_cycle';
        END IF;
        arriba := arriba + 1;
        SELECT parent_team_id INTO sube FROM teams WHERE id = sube;
    END LOOP;
    WITH RECURSIVE baja AS (
        SELECT NEW.id AS id, 0 AS n
        UNION ALL
        SELECT t.id, b.n + 1 FROM teams t JOIN baja b ON t.parent_team_id = b.id WHERE b.n < 5
    )
    SELECT max(n) INTO abajo FROM baja;
    IF arriba + abajo > 4 THEN
        RAISE EXCEPTION 'los equipos anidan como mucho cinco niveles'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'teams_parent_depth';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
-- jighub:compatible: sin padre no rechaza nada de lo que escribe la versión anterior
CREATE TRIGGER jighub_equipo_padre BEFORE INSERT OR UPDATE OF parent_team_id ON teams
    FOR EACH ROW EXECUTE FUNCTION jighub_equipo_padre();

-- Cada equipo con él mismo (distance 0) y con cada antepasado. Sin recursión a propósito: el tope de cinco niveles la hace
-- finita y un ciclo que se colara no la cuelga. linked_at es desde cuándo vale el enlace.
CREATE VIEW team_lineage WITH (security_invoker = true) AS
SELECT t.id AS team_id, t.org_id, t.id AS ancestor_id, 0 AS distance, t.created_at AS linked_at FROM teams t
UNION ALL
SELECT t.id, t.org_id, t.parent_team_id, 1, t.parent_set_at FROM teams t WHERE t.parent_team_id IS NOT NULL
UNION ALL
SELECT t.id, t.org_id, a.parent_team_id, 2, GREATEST(t.parent_set_at, a.parent_set_at)
FROM teams t JOIN teams a ON a.id = t.parent_team_id
WHERE a.parent_team_id IS NOT NULL
UNION ALL
SELECT t.id, t.org_id, b.parent_team_id, 3, GREATEST(t.parent_set_at, a.parent_set_at, b.parent_set_at)
FROM teams t JOIN teams a ON a.id = t.parent_team_id JOIN teams b ON b.id = a.parent_team_id
WHERE b.parent_team_id IS NOT NULL
UNION ALL
SELECT t.id, t.org_id, c.parent_team_id, 4, GREATEST(t.parent_set_at, a.parent_set_at, b.parent_set_at, c.parent_set_at)
FROM teams t JOIN teams a ON a.id = t.parent_team_id JOIN teams b ON b.id = a.parent_team_id JOIN teams c ON c.id = b.parent_team_id
WHERE c.parent_team_id IS NOT NULL;

-- Quién llega a cada equipo y recibe lo que se le da: sus miembros y los de sus subequipos. member_of es el equipo donde
-- está apuntada la persona.
CREATE VIEW team_reach WITH (security_invoker = true) AS
SELECT l.ancestor_id AS team_id, m.org_id, m.user_id, m.team_id AS member_of,
       GREATEST(m.created_at, l.linked_at)::timestamptz AS created_at
FROM team_members m JOIN team_lineage l ON l.team_id = m.team_id;

-- +goose Down
DROP VIEW team_reach;
DROP VIEW team_lineage;
DROP TRIGGER jighub_equipo_padre ON teams;
DROP FUNCTION jighub_equipo_padre();
ALTER TABLE teams DROP COLUMN parent_team_id, DROP COLUMN parent_set_at;
