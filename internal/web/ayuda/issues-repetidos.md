---
titulo: Issues que se repiten
resumen: Que aparezca solo un issue cada semana o cada mes.
grupo: Conceptos de jig en la web
orden: 18
---

Quien mantiene un proyecto puede pedir que un issue aparezca solo: revisar dependencias cada lunes, rotar claves cada mes. Está en los ajustes del proyecto, pestaña *Automatizaciones*, enlace *Issues que se repiten*.

## Qué se escribe

- El título.
- El texto, o una [plantilla de issue](/ayuda/issues) del proyecto. La plantilla se lee cada vez, así que si cambia, el siguiente issue sale con lo nuevo. De un formulario salen sus apartados con el valor inicial o vacíos, y sus casillas sin marcar, también las obligatorias.
- Si quieres, etiquetas, responsables y tipo.
- Cada semana y qué día, o cada mes y qué día, y la hora.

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
- No se editan: se borra y se crea otro.
- Borrar la repetición no borra los issues que creó. Traspasar el proyecto a otra dueña borra las repeticiones.

## Por la API

`/api/v1/projects/{org}/{proyecto}/recurring-issues` permite verlas, crearlas, pausarlas y borrarlas. Ver la [referencia de la API](/api/).
