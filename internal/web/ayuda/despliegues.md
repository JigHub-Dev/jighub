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

- **Solo las personas y equipos elegidos** despliegan (nombres de usuario y `organización/equipo`; hasta 20 de cada). Los agentes no despliegan ahí, tampoco los de un equipo, y elegir a alguien no le da el permiso de desplegar. Sin esta opción, despliega quien puede entrar cambios, también sus agentes.
- **Pide visto bueno**: lo da o lo niega una persona con permiso de aprobar que no lo pidió ni responde del agente que lo pidió, y solo en la web, con su sesión. Ningún token aprueba, tampoco el tuyo.
- **Quien escribió lo que entra no da el visto bueno** (apagado de fábrica): tampoco quien responde del agente que lo escribió, aunque el pedido lo haya hecho otra persona. «Lo que entra» va de lo puesto en ese entorno al `@N` pedido. Si así no queda nadie que pueda aprobar, la pantalla, `get_deployment` y `jh despliegue ver` lo dicen. La API, MCP y `jh entornos` lo enseñan como `authors_cannot_approve`; se cambia solo en la web, como las demás reglas del entorno.
- **Solo @N ya verificados**: no se puede pedir un `@N` posterior al último verde, ni uno que todavía lleve un cambio que el verificador revirtió después (el verde es del tronco: un `@N` intermedio puede contener lo que se quitó más tarde). Volver atrás sigue permitido.

Además puede **hacer esperar** a un despliegue ya autorizado:

- **Espera programada**: unos minutos (hasta 30 días) desde que se pide, por si alguien quiere cancelarlo.
- **Ventana de despliegue**: unos días de la semana y unas horas, en una zona horaria. Fuera de ella no empieza.
- **No desplegar durante una congelación** de todo el proyecto o del tronco principal.

Mientras espera, marcarlo como en curso o correcto se niega (`409 waiting`, con el porqué y cuándo podrá). Cuando ya puede, sale el aviso y el webhook con la acción `ready`. La **vuelta atrás no espera**. Una persona que ajusta el proyecto puede **saltar la espera** en la web, escribiendo por qué; queda apuntado, y ningún token puede hacerlo. Saltar la espera no da el visto bueno.

Más reglas, también en los ajustes de cada entorno:

- **Solo lo que ya está en el entorno anterior** (el que va antes en el orden): `produccion` no admite un `@N` que no haya pasado por `pruebas`.
- **Tiempo mínimo en el entorno anterior** (hasta 30 días): el `@N` puede pedirse y aprobarse, pero no empieza hasta que lleva allí ese tiempo (cuenta desde que llegó, él o uno posterior; si el anterior vuelve atrás y lo quita, se vuelve a contar). Activa la regla anterior. La vuelta atrás no espera y saltar la espera también salta esta.
- **Solo versiones publicadas**: el `@N` tiene que ser el de una [versión](/ayuda/versiones) publicada. Si su versión está retirada, solo lo pide una persona. Volver atrás sigue permitido.
- **Quién da el visto bueno**: unas personas y equipos (`organización/equipo`) concretos. Elegir a alguien no le da permisos: sigue haciendo falta el de aprobar. El aviso y los recordatorios van solo a ellos.
- **Varios vistos buenos** (de 1 a 6), cada uno de una persona distinta. Uno solo que rechace basta para rechazar.
- **Caducidad**: un pedido que nadie decide en las horas que digas se cancela solo. Mientras espera, se recuerda cada día a quien puede decidir.
- **Uno a la vez**: no empieza otro despliegue mientras hay uno en curso, y un pedido nuevo cancela el que todavía esperaba de otro `@N`. La vuelta atrás no espera al que está en curso.

Los pedidos que puedes aprobar salen también en **Me toca revisar** (y en `review_queue` y `jh por-revisar`, motivo `despliegue`).

**Historial de decisiones**: quién dio o negó cada visto bueno, quién saltó una espera y qué caducó o fue sustituido. Se baja en CSV desde la pestaña Entornos, con `jh despliegue aprobaciones org/proyecto --csv`, o por `GET …/deployments/approvals?format=csv`; también con `deployment_approvals` en [MCP](/ayuda/agentes).

Un entorno protegido solo frena de verdad si el guion de despliegue pregunta antes de aplicar.

**Detalle** de cada despliegue (en el historial y en los pedidos abiertos): cómo va, qué le falta y todo lo que le pasó, con quién y cuándo.

## Toda la organización

`/orgs/{organización}/entornos` (enlazada desde los entornos de cada proyecto), `GET /api/v1/orgs/{organización}/environments`, `list_org_environments` y `jh org entornos` enseñan qué `@N` hay en cada sitio de todos los proyectos que puedes ver, con lo que espera visto bueno, lo que está en curso y lo bloqueado. Por API, MCP y `jh` dicen además desde cuándo está cada uno y por dónde va la punta, para ver lo atrasado.

## Preguntar antes de pedir

`GET …/environments/{entorno}/check?tx=N`, `check_deploy` o `jh entorno comprobar ORG/PROYECTO ENTORNO @N` (en vez del `@N` vale la etiqueta de una versión publicada o `latest`, con `release` en la API y MCP) dicen, sin apuntar nada, si el pedido se admitiría (y si no, por qué), cuántos vistos buenos haría falta y por qué no podría empezar todavía.

## Esperar desde un guion

Entre pedir y aplicar, el guion pone `jh esperar despliegue ORG/PROYECTO ID`: sale con 0 cuando está autorizado y ya no le toca esperar, con 7 si lo rechazan o cancelan (o si ya lo está aplicando otro) y con 9 si se acaba `--max`. Con `--fin` espera a que termine bien. Un agente por MCP usa `wait_for` con `for=deployment`.

## Lo que se queda en curso

Si el guion muere a medias, el despliegue se queda **en curso** y, en un entorno de uno a la vez, nada más empieza. Pon un **límite en curso** (hasta 7 días): pasado, se da por fallido, con el aviso y el webhook de siempre. Lo que está puesto no cambia.

**Qué subió con un despliegue**, para las notas (con uno que no ha terminado, lo que traería frente a lo puesto): el enlace «Qué subió» del historial, `GET …/environments/{entorno}/pending?deployment={id}`, `pending_deploy` con `deployment` o `jh entorno pendiente --despliegue ID`.

## Variables e insignia

Cada entorno puede llevar **variables** (una por línea, `NOMBRE=valor`, hasta 50) con lo que tu guion necesita saber de ese sitio. Las lee de `GET …/environments` (campo `variables`), de `list_environments` o de `jh entornos`. Las ve quien ve el proyecto, así que **no son para claves ni contraseñas**: lo que lo parece no se guarda.

Con **Insignia pública**, un proyecto público sirve `/{organización}/{proyecto}/insignia/entorno/{entorno}.svg` con el `@N` que hay puesto, para el README. No enseña nada más del entorno.

## Vuelta atrás automática

Cada entorno puede **volver atrás solo** (apagado de entrada). Actúa en dos casos:

- El despliegue acaba **fallido**, porque lo dice tu guion o porque pasa del límite en curso: jighub pide volver a poner lo último que acabó bien.
- **Fallan sus checks**: el verificador revierte un cambio que está puesto. jighub pide volver al `@N` correcto que no lo lleva.

Es un pedido de vuelta atrás como el tuyo, firmado por jighub, con el porqué en la nota y su aviso: lo aplica el guion. Si el entorno pide visto bueno, también lo pide. No hace nada si el entorno está bloqueado, si hay otro despliegue en curso o si lo que falló ya era una vuelta atrás. Si tu guion comprueba el servicio después de desplegar, apunta `fallido` cuando no pase.

## Bloquear un entorno

Cuando algo va mal y no quieres que nadie ponga nada encima, **bloquea** el entorno diciendo por qué (en su página, con `lock_environment` o con `jh entorno bloquear`). Puede hacerlo quien puede desplegar ahí, también un agente. Mientras esté bloqueado no empieza ningún despliegue, tampoco saltando la espera; la **vuelta atrás** sí entra. Lo quita quien lo puso o, en la web, quien pueda desplegar ahí o ajustar el proyecto.

El bloqueo frena también a las [tareas](/ayuda/tareas) que declaran ese `environment`: las automáticas no salen (al quitarlo salen sobre lo último), a mano se niega diciendo el porqué y las que esperaban se cancelan. Una que ya está corriendo sigue.

## Entornos que piden solos

Un entorno puede apuntar el pedido sin que nadie lo haga: con **cada `@N` verificado** nuevo, con **cada versión publicada** (sin las preliminares) o con **lo que acaba bien en el entorno anterior**. Con `pruebas` pidiendo cada verde y `produccion` pidiendo lo que acaba bien en `pruebas` y con visto bueno, solo queda aprobar. jighub sigue sin ejecutar nada: tu guion se entera por el webhook `deployment` o mirando los despliegues autorizados. Cada `@N` se pide una vez; si lo cancelas o lo rechazas, no vuelve a pedirse.

**Nadie da el visto bueno a lo suyo, tampoco aquí.** Como al pedido automático no lo firma nadie, no pueden aprobarlo quienes escribieron los cambios que entran (desde lo que hay puesto en ese entorno hasta el `@N` pedido) ni quien responde del agente que los escribió; quien solo los unió sí. Si así no queda nadie que pueda aprobarlo, la pantalla, `get_deployment` y `jh despliegue ver` lo dicen: hace falta otra persona con permiso de aprobar, o cancelar el pedido.

## Un despliegue

Lleva el entorno, el `@N`, una nota y un enlace al registro. En vez del `@N` se puede dar la etiqueta de una versión publicada, sin retirar y del tronco principal: en el campo de la web, en `release` en la API y en `record_deployment` (vale `latest` en las dos), y con `jh despliegue anotar org/proyecto produccion v1.2.0`. Pasa por estos estados: `pedido` (si el entorno pide visto bueno), `autorizado`, `en_curso`, y termina en `correcto`, `fallido`, `rechazado` o `cancelado`. Lo apuntado no se edita ni se borra.

Un pedido sin decidir dice quién puede dar el visto bueno (si el entorno elige personas o equipos) y cuándo caduca: en la API (`approvers`, `expires_at`), `get_deployment`, `record_deployment` y `jh despliegue ver` o `anotar`.

La página dice cuántos cambios faltan hasta la punta y frente al entorno anterior, con la lista. En la página de un cambio se ve en qué entornos está. Un cambio está en un entorno cuando el `@N` desplegado es igual o mayor; si entre medias se revirtió, se marca.

## Dónde se ve

A quien forma parte del proyecto, la portada le enseña en **Entornos** el `@N` de cada uno y cuánto le falta, y el Tronco marca **En** *entorno* junto al cambio que tiene puesto.

## Qué sale en una subida

Desde la página de un entorno, **Qué sale** reúne los cambios entre lo que tiene y la punta, agrupados por tarea, con los issues que corrigen (`fixes #12`) y un texto en Markdown para pegar en un aviso. Se puede comparar cualquier par de `@N` (`@0` es el principio), y en el historial **Qué subió** enseña lo que cambió cada despliegue correcto respecto al anterior.

Lo que ya estaba revertido al llegar no se cuenta como que sale. Si una reversión quita algo que estaba puesto, aparece en **Se retira**.

**Antes de subir** reúne lo que conviene mirar antes de poner ese tramo: las migraciones nuevas, cambiadas o borradas (de las SQL nuevas, lo que la versión puesta puede no soportar, como borrar una columna), las variables que entran o salen de los `.env.example` (solo los nombres), otros ejemplos de configuración que cambian, los archivos que dicen cómo se levanta (Dockerfile, compose, valores de Helm) y los cambios marcados como incompatibles (etiqueta `incompatible` o `breaking`, o un motivo con `BREAKING CHANGE` o `feat!:`). Se mira por nombres de archivo y por el texto del SQL: que no salga nada no demuestra que no haya nada. Sale en la página, al final del texto para pegar, en `before` de la API, en `pending_deploy` y en `jh entorno pendiente`; en el primer despliegue de un entorno no se miran archivos.

Por API, `GET …/environments/{nombre}/pending` devuelve lo mismo, con el texto en `text`, para que el guion lo publique donde quiera.

**Volver atrás** crea un pedido con el `@N` correcto anterior y avisa. No cambia nada por sí solo: lo aplica el guion.

## Cuando tu arreglo ya está puesto

Si abriste un issue (o lo abrió tu agente) y un cambio lo corrigió, recibes un aviso cuando ese cambio se despliega en el último entorno del proyecto. Hace falta poder ver los entornos del proyecto. El primer despliegue de un entorno no avisa.

## Subir lo del entorno anterior

En la página de un entorno, «Subir lo de pruebas (@N)» apunta aquí el mismo cambio que tiene el entorno anterior, con sus condiciones de siempre (permisos y visto bueno).

## Volver a intentar un despliegue

Si el último intento en un entorno falló, su página ofrece «Volver a intentar», que apunta otra vez el mismo @N con las mismas condiciones de siempre (permisos y visto bueno). La lista de entornos (API, `list_environments` y `jh entornos`) también lo dice, con el `@N` al que llevaría la vuelta atrás. Ojo: tras un `fallido` lo puesto sigue siendo el último correcto, así que la vuelta atrás va al anterior a ese.

## Métricas de despliegue

La página de cada entorno cuenta los últimos 30 días: despliegues y cuántos por semana, qué parte falló o hubo que volver atrás y cuánto tarda un cambio desde que entra en el tronco hasta que llega (la mediana). También con `deployment_metrics` en [MCP](/ayuda/agentes), `jh entorno metricas org/proyecto entorno` o `GET …/environments/{entorno}/metrics?days=90`.

## Un token para un solo entorno

Al crear un token en la web (el tuyo o el de un agente) puedes limitarlo a unos entornos: con `project.deploy` y `pruebas` puede pedir, mover, bloquear y cancelar despliegues en `pruebas` y en ningún otro. Solo resta: no salta las personas elegidas ni el visto bueno, y rotar el token conserva el límite. Lo demás que lleve el token no cambia.

## Desde un guion

jighub no despliega: tu guion le cuenta lo que hace. Antes de correrlo:

1. Crea el entorno en los ajustes del proyecto (el ejemplo usa `produccion`).
2. Crea un [token](/ayuda/tokens) con `project.read` y `project.deploy` (este permiso no deja escribir en el tronco) y ponlo en la variable `JIGHUB_DEPLOY_TOKEN`. La identidad de CI no sirve aquí: el token que entrega no vale en la API, y sus políticas no ofrecen desplegar, comentar ni reportar estados. Se le pasa a `curl` por la entrada estándar, para que no salga en la lista de procesos ni en los registros.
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

# Si le toca esperar (espera programada, ventana o congelación), esperar; después, decir que empieza.
while [ -n "$(jh "$api/deployments/$id" | jq -r '.waiting // empty')" ]; do sleep 60; done
jh -d '{"state":"en_curso"}' "$api/deployments/$id/status" >/dev/null || exit 1

# 3. Desplegar con tu orden de siempre y contar cómo terminó.
if ./desplegar.sh; then fin=correcto; else fin=fallido; fi
jh -d "{\"state\":\"$fin\"}" "$api/deployments/$id/status" >/dev/null
[ "$fin" = correcto ]
```

Los avisos salen por el webhook `deployment` y por [la API de eventos](/ayuda/api), con la acción `requested`, `authorized`, `ready` (acabó la espera), `status` o `rejected`. Llevan el entorno, el `@N` y el estado; la nota y el enlace se piden por la API.

## Topes

10 entornos por proyecto, 500 despliegues por proyecto y día, listas de 50.
