-- +goose Up
-- jighub:compatible: columnas nuevas con valor por defecto; el binario anterior no las nombra.
-- Qué se le pidió a jig al apuntar la marca (con qué cuenta y qué contenido) y, si una zona lo retuvo, en qué aprobación. La marca
-- viaja en el motivo, que se lee antes de que el cambio entre: solo la gasta el @N que coincida (internal/issues/marks.go).
ALTER TABLE change_marks
    ADD COLUMN expect   jsonb NOT NULL DEFAULT '{}',
    ADD COLUMN approval text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE change_marks DROP COLUMN expect, DROP COLUMN approval;
