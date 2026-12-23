-- Ventanas de congelación que aplica jigd (PETICIONES-A-JIG VC2, docs/diseno/VENTANAS-DE-CONGELACION.md): qué tiene jig de
-- cada una. Solo añade columnas con valor por omisión; la versión anterior las pasa por alto.
-- +goose Up
ALTER TABLE freeze_windows ADD COLUMN jig_id bigint; -- el identificador de la ventana en jigd; vacío si no la tiene
ALTER TABLE freeze_windows ADD COLUMN jig_exempt text[] NOT NULL DEFAULT '{}'; -- los `sub` que jig deja pasar
ALTER TABLE freeze_windows ADD COLUMN jig_removing boolean NOT NULL DEFAULT false; -- quitada aquí y sin confirmar en jig
ALTER TABLE freeze_windows ADD COLUMN jig_error text NOT NULL DEFAULT ''; -- por qué jig no la aceptó

-- +goose Down
ALTER TABLE freeze_windows DROP COLUMN jig_error;
ALTER TABLE freeze_windows DROP COLUMN jig_removing;
ALTER TABLE freeze_windows DROP COLUMN jig_exempt;
ALTER TABLE freeze_windows DROP COLUMN jig_id;
