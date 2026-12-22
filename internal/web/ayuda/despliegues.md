---
titulo: Entornos y despliegues
resumen: Qué @N del tronco está en cada sitio, quién lo puso y qué falta por subir.
grupo: Conceptos de jig en la web
orden: 16
---

La pestaña **Entornos** de un proyecto (`/{org}/{proyecto}/entornos`, dentro de Tronco) dice qué cambio del tronco está en cada sitio donde corre. jighub **no ejecuta nada ni entra en ningún servidor**: apunta, autoriza y avisa. Quien despliega es tu guion, o tú.

La ven quienes pertenecen al proyecto o a su organización. Un visitante no, aunque el proyecto sea público.

## Entornos

Se crean en los ajustes del proyecto, pestaña Entornos (hasta 10). Cada uno tiene un nombre corto (`produccion`, `pruebas`), una dirección opcional y un orden: cada entorno se compara con el anterior, así que pon `pruebas` antes que `produccion`.

Un entorno está **protegido** si tiene alguna de estas condiciones:

- **Solo las personas elegidas** despliegan. Los agentes no despliegan ahí. Sin esta opción, despliega quien puede entrar cambios, también sus agentes.
- **Pide visto bueno**: lo da una persona con permiso de aprobar que no lo pidió ni responde del agente que lo pidió.
- **Solo @N ya verificados**: no se puede pedir un `@N` posterior al último verde, ni uno que todavía lleve un cambio que el verificador revirtió después (el verde es del tronco: un `@N` intermedio puede contener lo que se quitó más tarde). Volver atrás sigue permitido.

Un entorno protegido solo frena de verdad si el guion de despliegue pregunta antes de aplicar.

## Un despliegue

Lleva el entorno, el `@N`, una nota y un enlace al registro. Pasa por estos estados: `pedido` (si el entorno pide visto bueno), `autorizado`, `en_curso`, y termina en `correcto`, `fallido`, `rechazado` o `cancelado`. Lo apuntado no se edita ni se borra.

La página dice cuántos cambios faltan hasta la punta y frente al entorno anterior, con la lista. En la página de un cambio se ve en qué entornos está. Un cambio está en un entorno cuando el `@N` desplegado es igual o mayor; si entre medias se revirtió, se marca.

## Dónde se ve

A quien forma parte del proyecto, la portada le enseña en **Entornos** el `@N` de cada uno y cuánto le falta, y el Tronco marca **En** *entorno* junto al cambio que tiene puesto.

## Qué sale en una subida

Desde la página de un entorno, **Qué sale** reúne los cambios entre lo que tiene y la punta, agrupados por tarea, con los issues que corrigen (`fixes #12`) y un texto en Markdown para pegar en un aviso. Se puede comparar cualquier par de `@N` (`@0` es el principio), y en el historial **Qué subió** enseña lo que cambió cada despliegue correcto respecto al anterior.

Lo que ya estaba revertido al llegar no se cuenta como que sale. Si una reversión quita algo que estaba puesto, aparece en **Se retira**.

Por API, `GET …/environments/{nombre}/pending` devuelve lo mismo, con el texto en `text`, para que el guion lo publique donde quiera.

**Volver atrás** crea un pedido con el `@N` correcto anterior y avisa. No cambia nada por sí solo: lo aplica el guion.

## Desde un guion

jighub no despliega: tu guion le cuenta lo que hace. Antes de correrlo:

1. Crea el entorno en los ajustes del proyecto (el ejemplo usa `produccion`).
2. Crea un [token](/ayuda/tokens) con `project.read` y `project.deploy` (este permiso no deja escribir en el tronco) y ponlo en la variable `JIGHUB_DEPLOY_TOKEN`. Se le pasa a `curl` por la entrada estándar, para que no salga en la lista de procesos ni en los registros.
3. Cambia la dirección, el entorno, el `@N` y `./desplegar.sh` por los tuyos. Hacen falta `curl` y `jq`.

```sh
api="https://tu-jighub/api/v1/projects/acme/web"
jh() { printf 'header = "Authorization: Bearer %s"\n' "$JIGHUB_DEPLOY_TOKEN" | curl -fsS -K - -H 'Content-Type: application/json' "$@"; }

# 1. Apuntar qué @N se va a desplegar y dónde.
pedido=$(jh -d '{"environment":"produccion","tx":128}' "$api/deployments") || exit 1
id=$(printf '%s' "$pedido" | jq -r .id)

# 2. Si el entorno pide visto bueno, esperar a que alguien lo dé o lo niegue.
while estado=$(jh "$api/deployments/$id" | jq -r .state); [ "$estado" = pedido ]; do sleep 30; done
[ "$estado" = autorizado ] || exit 1

# 3. Desplegar con tu orden de siempre y contar cómo terminó.
if ./desplegar.sh; then fin=correcto; else fin=fallido; fi
jh -d "{\"state\":\"$fin\"}" "$api/deployments/$id/status" >/dev/null
[ "$fin" = correcto ]
```

Los avisos salen por el webhook `deployment` y por [la API de eventos](/ayuda/api), con la acción `requested`, `authorized`, `status` o `rejected`. Llevan el entorno, el `@N` y el estado; la nota y el enlace se piden por la API.

## Topes

10 entornos por proyecto, 500 despliegues por proyecto y día, listas de 50.
