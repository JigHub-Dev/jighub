-- Desde cuándo un contenido del índice de texto está fuera de la punta (o desde cuándo se pidió por última vez estando fuera).
-- NULL: está en la punta o no se sabe, y no vence. Así un cambio de la punta solo escribe las filas que entran o salen, no todas
-- las vistas (`last_seen_at`, que ya no se usa). Las filas que ya había quedan sin marca hasta la primera limpieza.

-- +goose Up
ALTER TABLE code_file ADD COLUMN off_tip_at timestamptz;

-- +goose Down
ALTER TABLE code_file DROP COLUMN off_tip_at;
