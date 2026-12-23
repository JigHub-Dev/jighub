---
titulo: Automatizaciones
resumen: Reglas sin código para asignar, etiquetar, mover, archivar y avisar de issues.
grupo: Conceptos de jig en la web
orden: 17
---

Quien mantiene un proyecto puede pedirle a jighub que haga algunas cosas solo, en los ajustes del proyecto, pestaña *Automatizaciones*. No se escribe código: se elige una de estas reglas.

| Cuando | jighub |
| --- | --- |
| se abre un issue | lo asigna, lo pone en una columna de un tablero (si no está, lo añade) o le pone una etiqueta |
| a un issue abierto le ponen una etiqueta | lo mismo |
| entra un cambio que lo arregla | lo mismo |
| se cierra un issue | lo mismo, o lo archiva en un tablero |
| un issue abierto lleva los días que digas sin actividad | avisa en la bandeja a sus asignados; si no tiene, a ti |

En la pantalla eliges qué hacer (asignar, mover, etiquetar, archivar o avisar) y, en las tres primeras, cuándo. También se crean con `jh regla crear`, por MCP o por la API. Una regla no se edita: para cambiarla, bórrala y crea otra.

Para que aparezca un issue nuevo cada semana o cada mes, ver [Issues que se repiten](/ayuda/issues-repetidos).

## Antes de guardar

«Ver a qué afectaría» enseña los issues que coinciden hoy. Las reglas de abrir, etiquetar, arreglar y cerrar solo cuentan lo que pase **desde que las guardes**; la de issues parados también avisa de los que ya lo están.

## Cuándo actúa

jighub mira lo que se abre, se etiqueta, se arregla y se cierra cada minuto, y lo parado, cada hora. «Actividad» es cualquier cambio del issue: un comentario, una etiqueta, un asignado o su estado. Avisa una vez por cada parada: si el issue se mueve y vuelve a quedarse quieto, avisa otra vez.

Abajo de la pantalla queda lo que hizo cada regla, durante 90 días, también si la borras. Crear, pausar, encender y borrar reglas, y que jighub apague una, queda en la auditoría de la organización.

## Si una regla no actúa

`jh reglas` (por MCP, `list_automations`; por la API, `GET …/automations`) lo dice en cada regla:

- **Apagada sola**, con su explicación (`disabled_reason_text`): arregla lo que diga y enciéndela.
- **Encendida pero sin actuar** (`waiting_reason`): el proyecto está archivado, tiene los issues apagados o está sin enlace con su historia.
- **Frenada por el tope** (`throttled_at`): lo que falta entra en las horas siguientes.

Si no dice nada de eso: salvo la de issues parados, solo cuenta lo que pasó desde que se creó o se encendió, y lo que ya estaba hecho (ya tenía la etiqueta, el asignado o la columna) no se repite. `jh regla registro` (`automation_log`) enseña lo que sí hizo y por qué falló lo que falló.

## Permisos

La regla actúa con los permisos de quien la creó o la encendió por última vez, y se comprueban cada vez. Si esa persona pierde el permiso de ajustes del proyecto, la regla se apaga sola y quien mantiene el proyecto recibe un aviso. Asignar y etiquetar piden además poder ordenar el trabajo del proyecto (`project.land`); mover y archivar, poder editar los tableros de la organización, y el tablero tiene que ser de la misma organización.

Si la creas o la enciendes **con un token** (de una persona, de un agente o de una aplicación), la regla no puede más que ese token: se guarda lo que alcanzaba y vale lo más estrecho entre eso, lo que alcanza hoy y lo que puede la cuenta. Si el token se revoca, vence, se rota o deja de alcanzar, la regla se apaga y la pantalla dice por qué. Para quitarle el límite, una persona la pausa y la enciende desde la web.

Una regla se apaga sola también si desaparece su etiqueta, su tablero, su columna o la persona a la que asigna. Puedes encenderla otra vez cuando se arregle; queda a tu nombre.

Antes, lo que asignaba o movía una regla sí aplicaba las reglas del tablero («al añadir», «al asignar»). Ya no: si encadenabas una regla del proyecto con una del tablero, o dos del proyecto, ese segundo paso dejará de ocurrir. Pon en una sola regla del proyecto lo que quieras que pase.

## Límites

- 20 reglas por proyecto.
- 30 acciones por hora y regla, y 100 por hora y proyecto. Lo que no cabe espera a la hora siguiente. Borrar una regla y volver a crearla no reinicia la cuenta.
- Lo parado se mira cada hora, de 20 en 20: como mucho 20 avisos por hora y regla.
- Los días sin actividad, de 1 a 365.
- Una regla no dispara otra: la etiqueta que pone una regla no cuenta para las de «al etiquetar», las reglas del tablero no se aplican a lo que hace una regla y ninguna abre ni cierra issues.
- No mandan correo ni ejecutan nada tuyo.

## Archivados

Un issue archivado sale de las vistas del tablero y conserva sus valores. Vuelve si se reabre, si lo añades otra vez o con «Devolver al tablero» en los ajustes del tablero.

## Por la terminal y MCP

`jh reglas`, `jh regla crear`, `jh regla pausar`, `jh regla encender`, `jh regla borrar` y `jh regla registro`; `jh regla probar`; por MCP, `list_automations`, `preview_automation`, `create_automation`, `set_automation`, `delete_automation` y `automation_log`. Un agente puede usarlas si su token permite ajustar el proyecto: la regla nunca puede más que ese token.

## Por la API

`/api/v1/projects/{org}/{proyecto}/automations` permite verlas, crearlas, pausarlas y borrarlas, y `…/automations/preview` enseña a qué afectaría una. Ver la [referencia de la API](/api/).
