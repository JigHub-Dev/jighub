-- Los errores de entrega guardados antes de los textos fijos llevan direcciones internas y del resolutor, y se enseñan hasta
-- que la entrega se depura. Se cambian por un texto fijo, solo donde no hubo respuesta del destino; no se borra ninguna fila.
-- +goose Up
SELECT set_config('jighub.bypass', 'on', true);
-- jighub:compatible: solo cambia el texto de entregas que fallaron sin respuesta; la versión anterior lo lee igual, las entregas se depuran a los 30 días y son pocas las que tienen esos textos.
UPDATE webhook_deliveries SET error = 'no se pudo completar la petición'
WHERE status_code IS NULL AND (error LIKE '%dial %' OR error LIKE '%lookup %' OR error LIKE '% tcp %');
-- jighub:compatible: lo mismo en el historial de intentos; los intentos con código de estado no se tocan.
UPDATE webhook_deliveries d SET attempt_log = (
    SELECT jsonb_agg(CASE
        WHEN NOT a.v ? 'status' AND (a.v->>'error' LIKE '%dial %' OR a.v->>'error' LIKE '%lookup %' OR a.v->>'error' LIKE '% tcp %')
        THEN jsonb_set(a.v, '{error}', to_jsonb('no se pudo completar la petición'::text))
        ELSE a.v END ORDER BY a.n)
    FROM jsonb_array_elements(d.attempt_log) WITH ORDINALITY AS a(v, n))
WHERE EXISTS (SELECT 1 FROM jsonb_array_elements(d.attempt_log) AS a(v)
    WHERE NOT a.v ? 'status' AND (a.v->>'error' LIKE '%dial %' OR a.v->>'error' LIKE '%lookup %' OR a.v->>'error' LIKE '% tcp %'));

-- +goose Down
SELECT 1;
