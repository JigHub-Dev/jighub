# Rotar claves y secretos de una instalación

Qué claves tiene una instalación de jighub y cómo se cambia cada una. Ninguna orden de esta página imprime una clave.

`jighub admin claves` dice en qué estado están: de dónde sale la de cifrado y si abre todo, si hay un cambio a medias, las
claves de firma publicadas y las derivadas guardadas.

| Clave | Para qué | Cómo se rota | Qué se nota |
|---|---|---|---|
| Claves de firma (Ed25519, en la base) | Tokens de 5 minutos hacia jigd | Sola cada 30 días, o `jighub admin rotar-claves` | Nada |
| `JIGHUB_SECRET_KEY` (o `secret.key`) | Cifra lo que se guarda y deriva firmas | `jighub admin rotar-secreto`, en marcha o parado | Lo de abajo |
| Derivadas guardadas (avisos del teléfono, huellas, bajas de correo) | Lo que sale de la de cifrado y tiene algo fuera atado | `jighub admin claves renovar <nombre>`, solo si se filtraron | Según cuál |
| Sesiones, tokens personales y de aplicaciones | Entrar | `jighub admin cerrar-sesiones <usuario>\|--todas [--con-tokens]` | Hay que volver a entrar |
| Secreto de cliente de una aplicación OAuth | Que la aplicación se identifique | En sus ajustes («Rotar el secreto») | Nada: el anterior vale 24 horas. Si se filtró, rotar dos veces |
| Clave de firma de un destino de auditoría | Firmar cada envío | En la página del destino («Cambiar clave de firma») | Nada: 24 horas firmando con las dos. Si se filtró, cambiarla dos veces |
| Secreto de cada webhook | Firmar los envíos | En los ajustes del webhook (web, API, `jh webhook rotar-secreto`) | Nada: 24 horas firmando con los dos |
| `JIGHUB_METRICS_TOKEN` | Leer `/metrics` | Cambiarlo y reiniciar jighub y quien raspa | Métricas cortadas hasta que coincidan |
| Contraseña de PostgreSQL | jighub y los respaldos entran en la base | `ALTER ROLE … PASSWORD`, cambiarla en `.env` y recrear los servicios | Un reinicio |
| `S3_SECRET_KEY` (compose, MinIO o RustFS) | Guardar los respaldos | Cambiarla en `.env` y `docker compose up -d` | Un reinicio |

## Claves de firma

`jighub admin rotar-claves`. La nueva se publica al momento en `/.well-known/jwks.json` y se firma con ella **10 minutos
después**, cuando jigd ya la leyó (su copia del archivo se renueva cada minuto y el JWKS admite 5 minutos de caché). La
anterior sigue publicada 24 horas. No se cortan sesiones, ni tokens ya emitidos, ni jigd.

Si la clave privada pudo filtrarse: `jighub admin rotar-claves --ya`. La nueva firma al momento y las demás dejan de
publicarse; durante el minuto que jigd tarda en releer rechazará lo firmado con la nueva, y lo firmado con la robada deja
de valer en cuanto relee.

## `JIGHUB_SECRET_KEY`

Hazlo si se filtró o al irse quien la tenía. **Antes, un respaldo**, y guarda la clave vieja: los respaldos anteriores la
necesitan. Genera la nueva con `openssl rand -base64 32`. jighub no arranca con una clave que no abre nada de lo guardado: se
cambia por uno de estos dos caminos.

### En marcha, sin parar

1. Pon la nueva en `JIGHUB_SECRET_KEY` y la de antes en `JIGHUB_SECRET_KEY_ANTERIOR` (si estaba en `secret.key`, es el
   contenido de ese archivo) y reinicia jighub. Desde ahí lo nuevo se cifra y se firma con la nueva, y lo de antes sigue
   abriendo y valiendo.
2. `jighub admin rotar-secreto` vuelve a cifrar en una sola transacción lo que quede con la anterior. Se puede repetir. Si
   algo no lo abre ninguna de las dos, no cambia nada.
3. `jighub admin rotar-secreto --probar` confirma que la nueva lo abre todo sola.
4. Quita `JIGHUB_SECRET_KEY_ANTERIOR` y reinicia.

Con **varias copias de jighub a la vez** (actualización azul/verde, varias réplicas), da antes un paso más: deja la vieja en
`JIGHUB_SECRET_KEY` y pon la nueva en `JIGHUB_SECRET_KEY_ANTERIOR` en todas. Así, cuando las vayas cambiando en el paso 1,
ninguna se encuentra algo que no pueda abrir. No ejecutes el paso 2 hasta que todas tengan ya la nueva como actual.

En compose: edita `.env`, `docker compose up -d jighub`, `docker compose exec jighub /usr/local/bin/jighub admin
rotar-secreto`. En Helm, las dos van en `existingSecret`.

### Con jighub parado

Compose: `docker compose
stop jighub`, `docker compose run --rm -e JIGHUB_SECRET_KEY_NUEVA jighub admin rotar-secreto` con la nueva en esa variable,
ponla en `JIGHUB_SECRET_KEY` y `docker compose up -d jighub`.

### Qué se nota

Se recifran: claves de firma, verificación en dos pasos, webhooks, SSO, secretos y entregas de tareas, espejos,
importaciones, envío de auditoría y las derivadas guardadas. Por eso los avisos del teléfono, los enlaces de baja de correos
ya enviados y las claves filtradas ya marcadas siguen igual.

Lo que sale de la clave y no se guarda:

- Los enlaces firmados (imágenes, diseños, sitios privados), los buzones de las tareas en marcha y la dirección de entrada
  SSO de una organización privada siguen valiendo mientras esté `JIGHUB_SECRET_KEY_ANTERIOR`. Al quitarla, quien guarde esa
  dirección de entrada tiene que copiar la nueva de Seguridad. Rotando con jighub parado dejan de valer al momento.

## Derivadas guardadas

La primera vez que arranca, jighub deriva de la clave de cifrado las tres que tienen algo de fuera atado y las guarda
cifradas. Cambiar la de cifrado las conserva. **Si la clave de cifrado se filtró junto con la base, quien la tenga las
conoce**: renuévalas con `jighub admin claves renovar avisos-telefono` (cada persona vuelve a activar los avisos),
`… renovar huellas-claves` (una clave filtrada ya marcada puede volver a aparecer como nueva) y `… renovar baja-correo`
(los enlaces de baja ya enviados dejan de valer), y reinicia jighub.
