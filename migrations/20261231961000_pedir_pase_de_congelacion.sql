-- Pedir un pase para saltarse una congelación (docs/diseno/VENTANAS-DE-CONGELACION.md): quien no está en la excepción lo pide y
-- lo aprueba una persona que administra. Una petición es un pase que aún no vale: `pending` y con expires_at = created_at, así
-- que nada de lo que mira pases abiertos (expires_at > ahora) la cuenta.
-- +goose Up
-- jighub:compatible: columnas con valor por omisión o vacías; la versión anterior no las usa y ve las peticiones como pases ya
-- vencidos.
ALTER TABLE freeze_passes
    ADD COLUMN pending boolean NOT NULL DEFAULT false,
    ADD COLUMN approved_by uuid REFERENCES users (id) ON DELETE SET NULL;

-- +goose Down
DELETE FROM freeze_passes WHERE pending;
ALTER TABLE freeze_passes
    DROP COLUMN pending,
    DROP COLUMN approved_by;
