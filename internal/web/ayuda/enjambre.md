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

## Reversiones retenidas

El servidor solo revierte por su cuenta cuando un segundo ejecutor confirma quién rompió las pruebas. Con un solo runner no hay quien lo confirme: el cambio queda **retenido**, no se revierte, no se abre ningún incidente y el verde no avanza. **Verificación** lo enseña con su `@N`, el agente, las pruebas que fallan y lo que dijo jig, y la franja de estado avisa con **Retenido**.

Quien puede entrar cambios en el proyecto decide:

- **Revertirlo**, con el botón **Revertir** o con `jig revert @N --reason "motivo"`. También vale entrar un cambio que lo arregle.
- **Descartar la sospecha**, si es una falsa alarma: `jig verify --dismiss @N "motivo" --project <proyecto>`. Se escribe en la máquina del servidor: por red, jig pide para esto un permiso de administración que jighub no da. La sospecha también se quita sola cuando la batería completa pasa, con ese cambio dentro, en un ejecutor distinto del que lo acusó.

Para que el servidor revierta solo hacen falta dos runners con claves distintas. Si los dos son del mismo responsable cuentan como uno, salvo que la instalación lleve `trust_own_org_runners` en `jigd.toml`.

## Aprobaciones

Un proyecto puede declarar **zonas protegidas** en su `jig.toml`. Un `land` que toca una de ellas no entra: queda pendiente (`A3`, `A4`...) hasta que una persona lo aprueba o lo rechaza. `/{org}/{proyecto}/aprobaciones` lista lo pendiente y permite decidir a quien tiene permiso de aprobar. Los agentes no aprueban. Nadie aprueba lo suyo: ni lo que escribió, ni lo que entró un agente suyo o lanzado con su token, ni un cambio en el que puso algo. Si no hay otra persona que pueda aprobar, invita a alguien como Mantenedor en los ajustes de acceso del proyecto.

La tarjeta enlaza a lo que cambiaría (**Ver sus cambios antes de decidir**). Ahí las cadenas que parecen claves van tapadas. Con un jig antiguo en el servidor no hay contenido que enseñar y la tarjeta lo avisa: no apruebes sin haberlo visto.

También salen las retenidas en los demás troncos abiertos, con el nombre del tronco; el historial deja elegir cuál mirar.

Quién decide queda registrado con su identidad, no con un nombre declarado.

## Zonas protegidas

Una zona es un grupo de rutas con nombre. De fábrica un proyecto no protege ninguna: se declaran en el `jig.toml` del tronco.

```toml
[[approval.zones]]
name = "pagos"
paths = ["src/pagos/**", "migraciones/**"]
```

Quitar o cambiar las zonas también espera la aprobación de una persona.

Dónde se ven:

- En **Código**, las carpetas y los archivos protegidos llevan la marca **zona protegida**. En la página de un archivo dice además cuál.
- Al editar, subir, mover o eliminar, un aviso lo dice antes de guardar.
- En la página de un cambio, el panel **Zonas protegidas** enseña las rutas que la dispararon y quién lo aprobó.
- En **Comparar**, una franja dice qué zonas toca el rango y cuántos archivos de cada una.
- En **Aprobaciones**, **Política de aprobación** lista las zonas vigentes.

Si jighub no puede saber si una ruta está en una zona, lo dice donde escribes o apruebas: cuenta con que puede estarlo. Las marcas y la franja de **Comparar** son solo del tronco principal.

## Notas de un incidente

Quien escribe una nota en un incidente puede borrarla. Se borra para siempre y queda registro de que se borró.

Relacionado: [Tronco, @N, verde y reversión](/ayuda/tronco), [Revisión, aprobaciones y propuestas](/ayuda/revision), [Para mirar y avisos](/ayuda/para-mirar).
