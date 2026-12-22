-- No hace nada. Retroceder `touch_tip` desde aquí no servía: la versión anterior, aún en marcha mientras se migra, volvía a recorrer
-- esos @N con las mismas 1000 rutas y adelantaba el puntero. Lo arregla el código nuevo (index.RepairPaths). Se queda por el número.
-- +goose Up
SELECT 1;

-- +goose Down
SELECT 1;
