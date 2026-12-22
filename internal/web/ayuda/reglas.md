---
titulo: Reglas de la organización
resumen: El mínimo que una organización pide a todos sus proyectos, y qué pasa con lo que ya no cumple.
grupo: Cuentas y permisos
orden: 25
---

Una organización fija un mínimo para todos sus proyectos. Un proyecto puede pedir más en lo suyo; nunca menos.

## Qué se puede pedir

| Regla | Dónde se pone | Efecto |
|---|---|---|
| Visibilidad máxima: interno o privado | Organización | Ningún proyecto nace ni pasa a algo más abierto, venga de la web, la API, una importación, una migración o un derivado. |
| Revisión exigida | Organización o proyecto | Al tronco principal solo entra una propuesta que une una persona que no puso nada en ella. |
| Caducidad máxima de tokens, de 1 a 90 días | Organización o proyecto | Un token más largo no sirve ahí. El más corto de los dos topes es el que rige. |
| Segundo paso obligatorio | Organización, en Seguridad | Sin passkey ni verificación en dos pasos no se abren sus proyectos. |
| Sin envío a repositorios externos | Organización | Ningún proyecto envía su código a un git de fuera ([envío a git](/ayuda/espejo-saliente)); los envíos que haya se paran. |

Las cambian los dueños desde la web, confirmando que son ellos: en la organización, pestaña **Reglas**; en un proyecto, **Ajustes, Reglas**. Cada cambio queda en la auditoría. La [API](/ayuda/api) las deja leer, no cambiar.

## Con revisión exigida

- El editor y la subida de archivos de la web crean una propuesta, también a quien tiene permiso de escritura.
- `jig land`, CI y los agentes no llevan permiso de entrada directa, y `jig start`, `sync` y `resolve` tampoco funcionan
  en ese proyecto. Sube el cambio como propuesta desde la web o la API.
- La propuesta la une una persona con permiso de escritura que no la haya escrito ni editado, ni ella ni un agente suyo.
- Los espejos entrantes y «Traer del original» se detienen; la pantalla lo dice antes de encender la regla y en cada proyecto.
- Revertir sigue entrando sin revisión cuando es la reversión exacta que calcula el servidor: un tronco roto no espera. Si
  choca, no entra nada; lo que arregles a mano va como propuesta. Revertir una reversión (también las del verificador) vuelve
  a meter código, así que pide propuesta. Revertir un cambio normal devuelve lo que había antes de él, también lo que entró
  antes de la regla sin revisión.

Los permisos hacia jig que ya estaban emitidos duran como mucho 5 minutos.

## Lo que ya no cumple

Activar una regla no cierra, borra ni revoca nada por sí sola. La pestaña **Reglas** de la organización lista lo que no cumple:

- **Proyectos más abiertos que el tope:** siguen así hasta que un dueño los cierre. Una vez cerrados no se vuelven a abrir.
- **Tokens personales y de agentes más largos:** los emitidos antes de la regla valen hasta su fecha.
- **Aplicaciones y máquinas conectadas:** se renuevan solas, así que dejan de servir en la organización cuando pasan los días del tope contados desde que rige. Iniciar la sesión otra vez empieza el plazo de nuevo.
- **Tokens SCIM:** valen hasta su fecha.

## Revocar lo que no cumple

La pestaña **Reglas** dice cuántas credenciales no cumplen y siguen sirviendo. **Revocar las que no cumplen** no se puede deshacer:

- Los tokens de los agentes de la organización y lo que solo sirve en ella se revocan del todo. Si cae un token SCIM, la sincronización se para hasta que pongas otro.
- Las que también sirven fuera dejan de servir aquí y siguen igual en lo demás.

En **Ajustes, Reglas** de un proyecto, el mismo botón solo corta en ese proyecto. Acortar el tope más adelante no devuelve el plazo a nada: lo emitido con la regla puesta que pase el tope nuevo deja de servir en el acto.

Las reglas solo pesan sobre los proyectos de la organización: un token que además sirve en otra sigue sirviendo allí.

Relacionado: [Permisos, roles y visibilidad](/ayuda/permisos), [Tokens](/ayuda/tokens).
