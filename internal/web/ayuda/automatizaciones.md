---
titulo: Automatizaciones
resumen: Reglas sin código para asignar, mover, archivar y avisar de issues.
grupo: Conceptos de jig en la web
orden: 17
---

Quien mantiene un proyecto puede pedirle a jighub que haga algunas cosas solo, en los ajustes del proyecto, pestaña *Automatizaciones*. No se escribe código: se elige una de estas reglas.

| Cuando | jighub |
| --- | --- |
| a un issue abierto le ponen una etiqueta | lo asigna a una persona o un agente |
| a un issue abierto le ponen una etiqueta | lo pone en una columna de un tablero (si no está, lo añade) |
| se cierra un issue | lo archiva en un tablero |
| un issue abierto lleva los días que digas sin actividad | avisa en la bandeja a sus asignados; si no tiene, a ti |

Para que aparezca un issue nuevo cada semana o cada mes, ver [Issues que se repiten](/ayuda/issues-repetidos).

## Antes de guardar

«Ver a qué afectaría» enseña los issues que coinciden hoy. Las reglas de etiquetar y de cerrar solo cuentan lo que pase **desde que las guardes**; la de issues parados también avisa de los que ya lo están.

## Cuándo actúa

jighub mira las etiquetas y los cierres cada minuto, y lo parado, cada hora. «Actividad» es cualquier cambio del issue: un comentario, una etiqueta, un asignado o su estado. Avisa una vez por cada parada: si el issue se mueve y vuelve a quedarse quieto, avisa otra vez.

Abajo de la pantalla queda lo que hizo cada regla, durante 90 días, también si la borras. Crear, pausar, encender y borrar reglas, y que jighub apague una, queda en la auditoría de la organización.

## Permisos

La regla actúa con los permisos de quien la creó o la encendió por última vez, y se comprueban cada vez. Si esa persona pierde el permiso de ajustes del proyecto, la regla se apaga sola. Asignar pide además poder ordenar el trabajo del proyecto (`project.land`); mover y archivar, poder editar los tableros de la organización, y el tablero tiene que ser de la misma organización.

Si la creas o la enciendes **con un token** (de una persona, de un agente o de una aplicación), la regla no puede más que ese token: se guarda lo que alcanzaba y vale lo más estrecho entre eso, lo que alcanza hoy y lo que puede la cuenta. Si el token se revoca, vence, se rota o deja de alcanzar, la regla se apaga y la pantalla dice por qué. Para quitarle el límite, una persona la pausa y la enciende desde la web.

Una regla se apaga sola también si desaparece su etiqueta, su tablero, su columna o la persona a la que asigna. Puedes encenderla otra vez cuando se arregle; queda a tu nombre.

## Límites

- 20 reglas por proyecto.
- 30 acciones por hora y regla, y 100 por hora y proyecto. Lo que no cabe espera a la hora siguiente. Borrar una regla y volver a crearla no reinicia la cuenta.
- Lo parado se mira cada hora, de 20 en 20: como mucho 20 avisos por hora y regla.
- Los días sin actividad, de 1 a 365.
- Una regla no dispara otra: ninguna pone etiquetas ni cierra issues.
- No mandan correo ni ejecutan nada tuyo.

## Archivados

Un issue archivado sale de las vistas del tablero y conserva sus valores. Vuelve si se reabre, si lo añades otra vez o con «Devolver al tablero» en los ajustes del tablero.

## Por la API

`/api/v1/projects/{org}/{proyecto}/automations` permite verlas, crearlas, pausarlas y borrarlas, y `…/automations/preview` enseña a qué afectaría una. Ver la [referencia de la API](/api/).
