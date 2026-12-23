-- +goose Up
-- El plan gratis pasa de 3 a 10 proyectos. Solo si sigue en el valor de fábrica: un tope que la administración haya
-- cambiado se respeta. Ningún otro límite cambia.
-- jighub:compatible: una fila del catálogo de planes; el binario anterior lee el tope de la base y admite 10.
UPDATE plans SET limit_projects = 10 WHERE key = 'gratis' AND limit_projects = 3;

-- +goose Down
UPDATE plans SET limit_projects = 3 WHERE key = 'gratis' AND limit_projects = 10;
