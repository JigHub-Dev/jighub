---
titulo: jighub en el teléfono
resumen: Instalar jighub desde el navegador y recibir avisos cuando algo se rompe o te piden decidir.
grupo: Conceptos de jig en la web
orden: 17
---

jighub se instala desde el navegador, sin tienda de aplicaciones, y puede avisarte en ese dispositivo aunque no tengas la página abierta. Los avisos se activan en [Ajustes, Teléfono](/ajustes/telefono), uno por dispositivo.

Los avisos (notificaciones push) vienen apagados de fábrica. Quien instala jighub los enciende con `JIGHUB_PUSH=on`, y el servidor necesita salida https al servicio de avisos de cada navegador.

## Instalarlo

- **iPhone y iPad**: abre jighub en Safari, toca Compartir y luego «Añadir a pantalla de inicio». Los avisos necesitan iOS 16.4 o posterior y abrir jighub desde ese icono; todavía no los hemos probado en un aparato real.
- **Android**: en el menú del navegador, «Instalar aplicación» o «Añadir a pantalla de inicio».
- **Ordenador**: los avisos funcionan en el navegador, instalado o no.

## Qué llega

Se elige por dispositivo:

- **Algo se rompió**: incidentes, reversiones, reparaciones pendientes, la cola de land atascada y resultados de seguridad graves nuevos de un análisis (solo si puedes entrar cambios en ese proyecto).
- **Te piden revisión o aprobación**: aprobaciones de zonas, propuestas que esperan tu respuesta y pedidos de revisión. Con este mismo interruptor llegan las novedades de las propuestas que sigues.
- **Te mencionan**.
- **Un agente te pregunta**: el aviso dice cuándo vence la pregunta y si tiene respuesta por defecto. Lo que escribió el agente se lee en la página, no en el aviso. Solo llega mientras espera respuesta.
- **Un agente tuyo dice que está atascado**.
- **Un agente tuyo lleva más de 2 horas sin actividad** en una carpeta que sigue ocupada: el [aviso de agente parado](/ayuda/para-mirar), sin la tarea. Si no se sabe quién responde por él, lo recibe quien administra.
- **El enjambre de un proyecto se atasca**: las [alertas de atasco](/ayuda/enjambre).
- **Un tope o un presupuesto**: un agente parado o en pausa, y un presupuesto de tokens cerca del tope o agotado.
- **La cola de agentes de un proyecto se queda sin tareas**: [cuántas terminaron y cuántas quedaron agotadas](/ayuda/cola-de-agentes). Es el único que viene apagado.

Al tocar el aviso se abre la página donde se resuelve. Si en ese navegador no tienes sesión, sale la pantalla de entrar y, al entrar, vuelves a esa página. Con los enlaces de los correos de avisos pasa lo mismo.

Los resúmenes de lo que hacen los agentes no van al teléfono. Con un proyecto en silencio, de su conversación solo suenan las menciones: las respuestas y lo que sigues a mano quedan en la bandeja. Los bloqueos y los agentes que silenciaste valen igual que en [Para mirar](/ayuda/para-mirar), y antes de enviar se comprueba otra vez que puedes leer aquello. Las menciones que no salen por correo porque quien escribe pasó su cupo tampoco van al teléfono.

## Cuándo llega

A cada dispositivo sale como mucho un aviso por minuto y 8 por hora: si hay varios pendientes, van juntos, y lo que no cabe en la hora sale en la siguiente. Algo roto sale sin esperar a la hora. En las horas de silencio, que van en la zona horaria del dispositivo, no sale nada, y al terminar llega un resumen.

## Qué se ve en la pantalla

Por defecto el aviso solo dice de qué clase es. Si enciendes «El aviso dice de qué trata», lleva el proyecto (`organización/proyecto`), el título y parte del texto, que puede leer cualquiera que mire el teléfono bloqueado.

## Cuándo deja de llegar

- Al cerrar la sesión con la que lo activaste, al cerrarla desde [Sesiones](/ajustes/sesiones) o cuando caduca (dura como mucho 30 días). El dispositivo sigue en la lista, marcado «Sin sesión: no recibe», con lo que elegiste. Cuando vuelves a entrar en ese navegador, vuelve a recibir.
- Al quitar el dispositivo de la lista. Ese no vuelve solo: hay que activarlo otra vez con el botón. jighub nunca apunta un dispositivo sin que lo pidas.
- Si el servicio de avisos deja de reconocerlo o falla diez veces seguidas.

Caben diez dispositivos por cuenta; si ya los tienes y activas otro, se quita el más antiguo de los que están sin sesión. Con «Enviar aviso de prueba» compruebas que uno recibe.

## Por dónde pasan

El aviso viaja por el servicio del navegador (Google, Mozilla, Apple o Microsoft). El contenido va cifrado de tu jighub al navegador; esos servicios ven cuándo se envía y a qué dispositivo. Si en esta instalación están apagados, la página de Teléfono lo dice.
