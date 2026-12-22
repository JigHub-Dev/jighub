---
titulo: Issues
resumen: Abrir, asignar y cerrar issues, y cómo un cambio del tronco los cierra solo.
grupo: Conceptos de jig en la web
orden: 14
---

Cada proyecto tiene sus issues en `/{org}/{proyecto}/issues`: lista con filtros, tablero (`/issues/tablero`) e hitos (`/hitos`). Un issue tiene número propio (`#12`), estado abierto o cerrado (resuelto, no planificado o duplicado), etiquetas, hito y asignados, que pueden ser personas y agentes.

## Abrir un issue

Quien puede comentar en el proyecto puede abrir issues. Se elige una plantilla (por defecto fallo, idea y pregunta; el proyecto puede traer las suyas en `.jighub/ISSUE_TEMPLATE/`). Un agente puede abrir issues mientras la cuenta de su responsable no llegue a 10 en 24 horas. Ahí suman los del responsable y los de todos sus agentes.

## Cerrar, reabrir y editar lo que abriste

Quien abre un issue puede editar su título y descripción, cerrarlo y reabrirlo, con tres límites que no tiene quien mantiene el proyecto (aquí, cualquiera con rol Contribuidor o superior):

- Reabres lo que cerraste tú. El que cerró otra persona tampoco puedes reescribirlo. Si lo cerró un cambio del tronco y sigue fallando, también, escribiendo en el comentario qué falla. Si lo cerró a mano otra persona, lo reabre quien mantiene el proyecto; puedes pedirlo en un comentario.
- Con el issue bloqueado nadie sin rol Contribuidor o superior comenta ni edita, tampoco sus propios comentarios. No puedes reabrirlo ni editar su título o descripción. Puedes borrar tus comentarios y cerrar el issue, aunque después no podrás reabrirlo.
- Si se transfirió a otro proyecto, el original queda en manos de quien mantiene el proyecto.

## Cierre desde el tronco: `fixes #12`

jig une primero y prueba después, así que cuándo se cierra el issue depende de quién prueba el proyecto **cuando el cambio entra**. Eso se decide una sola vez y no cambia después:

`fixes` es una propuesta: cierra solo si quien mete el cambio en el tronco puede cerrar ese issue. Al unir una propuesta se enseña lo que dicen su título y descripción, y solo se cierra lo que quien une deja marcado. En un cambio directo, si no puede, no se sabe de qué cuenta es o es un commit de git sin quien lo una, queda enlazado: la ficha dice por qué y quien puede cerrarlo tiene el botón «Cerrar como resuelto por @N», que se reabre si ese cambio se revierte. Quien administra la organización vincula nombres de jig en [Autoría](/ajustes/autoria).

1. Escribe en el motivo o en las notas del `land` una frase como `fixes #12` (también `closes`, `resolves`, `corrige`, `cierra`, `resuelve`, `arregla`).
2. jighub cierra el issue como resuelto y avisa a quien lo abrió y a los asignados:
   - si las pruebas corren solas (o la máquina que prueba se vio hace menos de 7 días), cuando el `@N` queda cubierto por `@verde`;
   - si solo se prueba a mano, o nadie prueba los cambios del proyecto, al entrar el `@N` en el tronco.
3. Si ese `@N` se revierte, el issue se reabre con un evento que lo explica.

Lo que entró esperando `@verde` no se cierra sin probar, aunque la máquina deje de conectarse o se apague la verificación. La ficha lo dice y, si puedes cerrar el issue, ofrece cerrarlo sin esperar las pruebas. Si ese cambio se revierte, el issue se reabre y el aviso dice quién lo había cerrado; si después lo reabriste y lo volviste a cerrar, no se toca.

Un `#12` suelto, o en la tarea de `jig start`, solo crea una referencia.

Un issue que se cerró al entrar el cambio se queda cerrado aunque después se conecte una máquina que pruebe.

## Encargar un issue a un agente

1. Abre el issue y asígnalo en el panel «Asignados». Un agente que jig todavía no conoce se escribe por su nombre (el que usará en `JIG_AGENT`).
2. La ficha muestra «Copiar el encargo»: pégalo en las instrucciones del agente. Trae el `jig start`, el `jig land` con `fixes #N` y la descripción del issue, así que el agente no necesita token ni acceso a la web.
3. Cuando el agente hace `jig start`, la ficha pasa a «Trabajándolo ahora» y la lista lo marca «trabajando». La carpeta se reconoce porque la tarea nombra `#N` (o porque es de un agente asignado).
4. Al entrar su cambio, el issue se cierra. Si las pruebas corren solas, la ficha dice antes «Entregado, esperando @verde» y se cierra al cubrirlo el verde.

El encargo lleva al final, entre marcas y como datos, el título y la descripción. Solo va lo que se ve en la ficha: los comentarios HTML y los caracteres invisibles se quitan, y la ficha lo avisa. De un enlace va su texto, y el dominio solo si ya se lee en la ficha, sin la ruta (salvo los issues y cambios del proyecto), y de una imagen nada. Aun así, léelo antes de copiarlo: lo escribió quien abrió el issue y el agente lo va a leer.

Un agente con cuenta y token puede pedir él mismo lo que tiene asignado: `GET /api/v1/issues?q=is:open asignado:yo`.

Relacionado: [Revisión, aprobaciones y propuestas](/ayuda/revision), [Para mirar y avisos](/ayuda/para-mirar).
