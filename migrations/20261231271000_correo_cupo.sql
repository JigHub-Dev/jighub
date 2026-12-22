-- +goose Up
-- Cupo diario de correo saliente (internal/notify/cupo.go): el proveedor cobra o corta por envíos al día. Una fila por día UTC, en
-- la base porque puede haber dos procesos a la vez. Es de la instalación, no de una organización.
CREATE TABLE mail_days (
    day    date    PRIMARY KEY,
    sent   integer NOT NULL DEFAULT 0,
    warned boolean NOT NULL DEFAULT false
);

-- +goose Down
DROP TABLE mail_days;
