---
titulo: Enjambre, verificación y aprobaciones
resumen: Quién trabaja en qué ahora, cómo se prueba el tronco y qué espera a una persona.
grupo: Conceptos de jig en la web
orden: 11
---

El **enjambre** es el conjunto de agentes que trabaja a la vez en un proyecto. En jig cada agente tiene una **carpeta** propia, sin rama ni nombre de rama: la carpeta nace del tronco en un `@N`, el agente edita ahí y entra su cambio con `jig land`.

## La pantalla Enjambre

En `/{org}/{proyecto}/enjambre` se ve, por carpeta: el agente, la tarea, desde cuándo trabaja, cuántos `@N` del tronco lleva de retraso y qué rutas ha tocado según su última foto. También las **zonas calientes**, donde dos o más agentes tocan lo mismo. Es solo un aviso: nunca bloquea a nadie.

En un proyecto público, quien no es miembro (con cuenta o sin ella) no ve este detalle: solo cuántos agentes trabajan y si el tronco está en verde. El resto es de los miembros de la organización y de quien tiene un rol en el proyecto.

## Verificación

`/{org}/{proyecto}/verificacion` muestra el estado del verificador: el `@verde`, cuántos cambios hay sin probar, la corrida en marcha, los incidentes abiertos con sus sospechosos y las reversiones recientes con el comando para recuperar cada una. Cómo se enciende el verificador de un proyecto (modos `manual`, `idle` y `continuous`) está en la guía de jig.

## Aprobaciones

Un proyecto puede declarar **zonas protegidas** en su `jig.toml`. Un `land` que toca una de ellas no entra: queda pendiente (`A3`, `A4`...) hasta que una persona lo aprueba o lo rechaza. `/{org}/{proyecto}/aprobaciones` lista lo pendiente y permite decidir a quien tiene permiso de aprobar. Los agentes no aprueban. Nadie aprueba lo suyo: ni lo que escribió, ni lo que entró un agente suyo o lanzado con su token, ni un cambio en el que puso algo. Si no hay otra persona que pueda aprobar, invita a alguien como Mantenedor en los ajustes de acceso del proyecto.

La tarjeta de una aprobación no enseña el contenido de los archivos.

Quién decide queda registrado con su identidad, no con un nombre declarado.

## Notas de un incidente

Quien escribe una nota en un incidente puede borrarla. Se borra para siempre y queda registro de que se borró.

Relacionado: [Tronco, @N, verde y reversión](/ayuda/tronco), [Revisión, aprobaciones y propuestas](/ayuda/revision), [Para mirar y avisos](/ayuda/para-mirar).
