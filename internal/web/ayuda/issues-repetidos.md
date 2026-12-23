---
titulo: Issues que se repiten
resumen: Que aparezca solo un issue o un plan cada día, semana o mes, también en la cola de agentes.
grupo: Conceptos de jig en la web
orden: 18
---

Quien mantiene un proyecto puede pedir que un issue aparezca solo: repasar las pruebas cada noche, revisar dependencias cada lunes, rotar claves cada mes. Está en los ajustes del proyecto, pestaña *Automatizaciones*, enlace *Issues que se repiten*.

## Qué se escribe

- El título.
- El texto, o una [plantilla de issue](/ayuda/issues) del proyecto. La plantilla se lee cada vez, así que si cambia, el siguiente issue sale con lo nuevo. De un formulario salen sus apartados con el valor inicial o vacíos, y sus casillas sin marcar, también las obligatorias.
- Si quieres, etiquetas, responsables y tipo.
- Cada día; cada semana o cada dos semanas, en uno o varios días; o cada mes y qué día; y la hora. Cada dos semanas cuenta desde la primera fecha que toca.

## Cambiarla

*Editar* cambia una repetición sin borrarla. Pide lo mismo que crearla como queda, y queda a tu nombre: desde entonces la abres tú, con los límites de tu token si usas uno. Sigue encendida o apagada como estaba, y la próxima fecha solo se mueve si cambias el horario. Las tareas de un plan se cambian por la API o con `jh`.

## Trabajo para el enjambre

«Cada lunes, actualizar dependencias», «cada noche, repasar las pruebas inestables»: una repetición puede además

- meter el issue en la [cola de agentes](/ayuda/cola-de-agentes), con su prioridad, lo que pide saber y, para repartirlo, las carpetas que toca, su talla y el nivel mínimo, o
- crear un plan entero: un issue padre y sus tareas, con dependencias, etiquetas y cuáles van a la cola. Es el mismo formato que el plan de una vez. Un plan no lleva plantilla, responsables ni tipo, y el proyecto tiene que admitir issues en blanco.

Estas las crea, pausa, ajusta y borra **solo una persona que pueda ordenar la cola** (`project.land`); no hace falta mandar en los ajustes. Un agente las ve, pero no las toca. En cada fecha quien las puso tiene que seguir pudiendo ordenar la cola: si no, se apagan.

Con los agentes del proyecto parados, el proyecto congelado, archivado o sin enlace, o la cola llena, no se crea nada y la lista dice que está esperando y por qué. Al levantarse se crea **una** y sigue con la fecha siguiente.

La página *Trabajo programado* del proyecto (enlazada desde la cola de agentes) dice de cada repetición la última vez y la próxima.

## Lanzar ahora

Una persona puede crear ya lo de una repetición, sin mover su horario: desde esa página, con `jh repeticion lanzar` o por la API. Sale a su nombre, pide lo mismo que crear la repetición, y no lanza si ya hay abiertas las que se toleran o si algo la tiene esperando.

## No duplicar

Si el último issue que creó la repetición sigue abierto (también si se llevó a otro proyecto), esa fecha se salta: no se abre otro, la próxima avanza y la lista dice qué día se saltó y por qué issue. Viene activado y se cambia en cada una.

Quien lo desactive tiene un tope: hasta 5 abiertas a la vez, o entre 2 y 10 si lo dice al crearla. Con el tope lleno, la fecha se salta igual.

Un plan cuenta como abierto mientras lo esté su issue padre **y** alguna de sus tareas: hechas todas las tareas, la siguiente vez sale otro aunque nadie haya cerrado el padre.

## Las horas son UTC

No hay zona horaria por persona. Si tu hora local cambia en verano o en invierno, el issue aparece una hora antes o después en tu reloj.

## Meses cortos

Si pides el día 29, 30 o 31 y el mes no llega, el issue se crea el último día del mes.

## Si se salta fechas

Si el proyecto estaba archivado, con los issues apagados, o jighub estuvo parado, al volver se crea **un solo** issue, no uno por cada fecha perdida. Pausar y volver a encender no recupera nada: sigue en la próxima fecha.

## Quién lo abre

El issue lo abre quien creó la repetición, o quien la encendió por última vez, y sus permisos se comprueban cada vez: ajustar el proyecto y comentar, y para poner etiquetas, responsables o tipo, ordenar el trabajo (`project.land`). Si se creó con un token, además queda limitada a él. Cuando algo deja de valer, o la plantilla desaparece, se apaga sola y la lista dice por qué.

Si quien la puso pierde el acceso al proyecto, o su cuenta queda suspendida o desactivada, no se abre ningún issue más a su nombre y quien mantiene el proyecto recibe un aviso en la bandeja. Cualquiera de ellos puede encenderla otra vez: desde entonces la abre esa persona.

Un responsable que ya no participa, o una etiqueta borrada, se saltan: el issue se crea igual.

## Límites

- 20 por proyecto.
- Lo que crea cuenta en los límites de escritura de quien la puso, igual que abrirlo a mano.
- Borrar la repetición no borra los issues que creó. Traspasar el proyecto a otra dueña borra las repeticiones.

## Por la API

`/api/v1/projects/{org}/{proyecto}/recurring-issues` permite verlas, crearlas, cambiarlas y pausarlas (`PATCH …/{id}`, solo lo que mandes), borrarlas y lanzarlas (`…/{id}/launch`). Con `queue` (más `priority` y `needs`) el issue entra en la cola; con `plan` se crea un plan. Ver la [referencia de la API](/api/).

Con `jh`: `repeticiones org/proyecto` y `repeticion crear|pausar|encender|ajustar|borrar|lanzar`; a `crear` y `ajustar`, `--cada dia|semana|dos-semanas|mes`, `--dia lunes,jueves`, `--cola`, `--prioridad`, `--necesita`, `--carpetas`, `--talla`, `--nivel`, `--plan ARCHIVO` y `--max-abiertas`. Por MCP: `list_recurring_issues`, `create_recurring_issue`, `set_recurring_issue`, `delete_recurring_issue` y `launch_recurring_issue` (solo con el token de una persona). Un agente necesita lo mismo que por la API y lo que cree actúa como mucho con los límites de su token.
