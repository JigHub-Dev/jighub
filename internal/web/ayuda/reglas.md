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
| Visibilidad máxima: interno o privado | Organización | Ningún proyecto nace ni pasa a algo más abierto, venga de la web, la API o un derivado. |
| Revisión exigida | Organización o proyecto | Al tronco principal solo entra una propuesta que une una persona que no puso nada en ella. |
| Caducidad máxima de tokens, de 1 a 90 días | Organización o proyecto | Un token más largo no sirve ahí. El más corto de los dos topes es el que rige. |
| Segundo paso obligatorio | Organización > Entrar y seguridad > Seguridad | Sin passkey ni verificación en dos pasos no se abren sus proyectos. Vale para miembros y colaboradores externos. |
| Sin envío a repositorios externos | Organización | Ningún proyecto envía su código a un git de fuera ([envío a git](/ayuda/espejo-saliente)); los envíos que haya se paran. |
| Vistos buenos mínimos para unir, y que caigan al entrar una versión nueva | Organización o proyecto | Ninguna propuesta se une con menos. Un proyecto puede pedir más. |
| Conversaciones resueltas | Organización o proyecto | Una propuesta con hilos abiertos en el diff no se une. |

Las cambian los dueños desde la web, confirmando que son ellos: en la organización, **Cambios > Reglas**; en un proyecto, **Ajustes > Cambios > Reglas**. Cada cambio queda en la auditoría. La [API](/ayuda/api) las deja leer, no cambiar. En un proyecto, los vistos buenos y las conversaciones resueltas se piden aparte, en la lista de Propuestas, «Antes de unir» (ver [Revisar una propuesta](/ayuda/cambios)).

## Con revisión exigida

- El editor y la subida de archivos de la web crean una propuesta, también a quien tiene permiso de escritura.
- `jig land`, CI y los agentes no llevan permiso de entrada directa, y `jig start`, `sync` y `resolve` tampoco funcionan
  en ese proyecto. Sube el cambio como propuesta desde la web o la API.
- La propuesta la une una persona con permiso de escritura que no la haya escrito ni editado, ni ella ni un agente suyo.
- «Traer del original» se detiene; la pantalla lo dice antes de encender la regla y en cada proyecto.
- Revertir sigue entrando sin revisión cuando es la reversión exacta que calcula el servidor: un tronco roto no espera. Si
  choca, no entra nada; lo que arregles a mano va como propuesta. Revertir una reversión (también las del verificador) vuelve
  a meter código, así que pide propuesta. Revertir un cambio normal devuelve lo que había antes de él, también lo que entró
  antes de la regla sin revisión.

Los permisos hacia jig que ya estaban emitidos duran como mucho 5 minutos.

## Lo que ya no cumple

Activar una regla no cierra, borra ni revoca nada por sí sola. La página **Cambios > Reglas** de la organización lista lo que no cumple:

- **Proyectos más abiertos que el tope:** siguen así hasta que un dueño los cierre. Una vez cerrados no se vuelven a abrir.
- **Tokens personales y de agentes más largos:** los emitidos antes de la regla valen hasta su fecha.
- **Aplicaciones y máquinas conectadas:** se renuevan solas, así que dejan de servir en la organización cuando pasan los días del tope contados desde que rige. Iniciar la sesión otra vez empieza el plazo de nuevo.
- **Tokens SCIM:** valen hasta su fecha.

## Revocar lo que no cumple

La página **Cambios > Reglas** dice cuántas credenciales no cumplen y siguen sirviendo. **Revocar las que no cumplen** no se puede deshacer:

- Los tokens de los agentes de la organización y lo que solo sirve en ella se revocan del todo. Si cae un token SCIM, la sincronización se para hasta que pongas otro.
- Las que también sirven fuera dejan de servir aquí y siguen igual en lo demás.

En **Ajustes > Cambios > Reglas** de un proyecto, el mismo botón solo corta en ese proyecto. Acortar el tope más adelante no devuelve el plazo a nada: lo emitido con la regla puesta que pase el tope nuevo deja de servir en el acto.

Las reglas solo pesan sobre los proyectos de la organización: un token que además sirve en otra sigue sirviendo allí.

## Privilegios de los miembros

En la misma página, los dueños quitan a quien no lo es lo que no quieren que haga. Valen también para sus agentes y sus tokens. Sin tocar nada, todo sigue como siempre.

| Privilegio | Qué cambia |
|---|---|
| Solo los dueños crean proyectos | Ni crear, ni derivar, ni traer un repositorio, ni usar una plantilla, ni recibir un traspaso. El agente de una organización tampoco crea. |
| Solo los dueños crean equipos | Los equipos que ya hay se siguen gestionando igual. |
| Solo los dueños dan acceso a gente de fuera | A quien no es de la organización solo le da un proyecto un dueño: ni el rol directo, ni una petición de acceso aprobada, ni una invitación o un enlace pendiente de otra persona. A los que ya estaban solo se les puede bajar el rol o quitar. El agente de un miembro cuenta como de dentro. |
| Hasta interno, o solo privado | Quien no es dueño de la organización no crea ni abre un proyecto por encima de eso, aunque sea dueño del proyecto. Cerrarlo se puede siempre. |

**Permiso base.** Ser miembro da en los proyectos internos y públicos el rol que se tiene en la organización. Los dueños pueden dejarlo en «como mucho contribuidor» o «como mucho lectura»: desde ese momento, para escribir o ajustar un proyecto hace falta un acceso directo o de un equipo. No toca los proyectos privados, ni a los dueños, ni los accesos dados a una persona o a un equipo. A un miembro que se queda corto por esta regla, la API, `jh que-puedo` y el MCP le dicen que es por ella; a quien no es de la organización no se le cuenta nada. Este sí cambia lo que la gente puede hacer en proyectos que ya existen; [Quién puede qué](/ayuda/quien-puede) enseña cómo queda.

Se cambian solo en la web. Un agente los lee con `jh organizacion privilegios <org>`, `GET /api/v1/orgs/{org}/member-privileges` o la herramienta `member_privileges`.

## Historial

`GET /api/v1/projects/{org}/{project}/rules/history`, la herramienta `rule_history` y
`{{terminal}} proyecto historial-reglas <organización/proyecto>` dicen quién cambió las reglas de un proyecto (congelaciones,
revisión, vistos buenos, marcadores protegidos y lo que pone la organización), qué frenaron y quién se las saltó, lo más
reciente primero. Lo ve quien tiene los ajustes del proyecto. Las zonas protegidas están en `jig.toml`: su historial es el de
ese archivo.

## Probar una zona antes de ponerla

`GET /api/v1/projects/{org}/{project}/rules/simulate?path=migrations/**&last=200`, la herramienta `simulate_zone` y
`{{terminal}} proyecto simular-zona <organización/proyecto> 'migrations/**'` dicen cuáles de los últimos cambios de principal
habría retenido una zona protegida con esos patrones, y de qué agentes. No cambian nada: la zona se escribe en `jig.toml`.

Relacionado: [Ventanas de congelación](/ayuda/congelacion), [Permisos, roles y visibilidad](/ayuda/permisos), [Tokens](/ayuda/tokens).
