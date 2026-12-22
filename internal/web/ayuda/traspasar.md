---
titulo: Traspasar un proyecto
resumen: Pasarlo a tu espacio personal o a otra organización.
grupo: Cuentas y permisos
orden: 27
---

Un proyecto puede cambiar de dueña sin perder su historia, sus issues, propuestas, discusiones, wiki ni versiones. Está en **Ajustes, Avanzado, Traspasar**.

## Quién puede

Una persona con su sesión que sea **dueña de la organización** que lo tiene y que además pueda **crear proyectos en el destino** (tu espacio personal, o una organización donde seas Mantenedor o Dueño). Pide confirmar que eres tú y escribir el nombre del proyecto.

## Pedírselo a otra persona u organización

Si no puedes crear proyectos allí, en la misma pantalla escribe el nombre de la persona u organización y pide el traspaso. Hace falta ser dueño de la organización que lo tiene, confirmar que eres tú y escribir el nombre del proyecto.

- La petición la contesta la persona, o un dueño de la organización, desde **Organizaciones**.
- Hasta que acepta no gana ningún acceso. Ve el origen, el nombre, quién lo pide, con qué visibilidad llegaría y cuántas cosas se conservan o se borran, sin sus nombres.
- Para aceptar confirma que es quien dice ser. Se vuelve a comprobar todo (también que sigas siendo dueño) y se hace el mismo traspaso. Quien acepta queda como Dueño del proyecto.
- Vence a los 7 días. La puedes anular antes. Solo hay una pendiente por proyecto.
- Hay topes: 10 peticiones al día, 3 al día a un mismo destino, y 30 días de espera si la rechazan.

## Quién conserva el acceso

- **Lo pierden** quienes llegaban por la organización de antes: su pertenencia, sus equipos y los agentes de esa organización.
- **Lo conservan** quienes lo tenían dado persona a persona, salvo que el destino los tenga bloqueados.
- Quien lo traspasa queda como Dueño del proyecto.
- Las invitaciones pendientes al proyecto se anulan.

La pantalla enseña las dos listas antes de confirmar.

## Qué se quita y hay que volver a poner

Secretos de tareas, runners asignados, políticas de identidad de CI, webhooks del proyecto, espejo, llave SSH, automatizaciones, issues que se repiten, lo que estaba puesto para «unir cuando pase», sitio web (se apaga) y las tarjetas en tableros de la organización de antes. Las etiquetas de esa organización que estaban puestas pasan a ser etiquetas del proyecto.

## Qué manda desde ese momento

Las reglas del destino: visibilidad máxima, redes permitidas, inicio de sesión único y revisión. Un proyecto **interno llega privado**. Cuenta en el cupo de proyectos y de espacio del destino.

## La dirección de antes

Lleva a la nueva a quien puede ver el proyecto; a los demás les responde como si no existiera. Queda reservada: nadie puede crear ahí otro proyecto. Si el proyecto vuelve, recupera su dirección. El nombre del proyecto en jig no cambia, así que las carpetas y órdenes `jig` siguen sirviendo.

## Cuándo no se puede

- Está archivado.
- No es público y tiene derivados, o es una copia de un proyecto que no es público.
- Tiene paquetes publicados.
- Hay una importación, una migración, una tarea, una subida o una unión de propuesta sin terminar.
- La administración lo tiene cerrado, o a una de las dos organizaciones.
- El destino ya usa ese nombre, o no le queda cupo.

Queda anotado en la auditoría de las dos organizaciones y se avisa a sus dueños.
