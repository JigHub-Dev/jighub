---
titulo: Llevarse todo e irse
resumen: El último día, paso a paso: qué bajar, qué no viene en cada archivo, cómo salir y qué se pierde.
grupo: Cuentas y permisos
orden: 40
---

Haz los pasos en este orden. Todas las descargas piden tu sesión, así que van antes de salir o de borrar la cuenta. Borrar no se puede deshacer.

## 1. Lo tuyo como persona

En [Tus datos](/ajustes/datos), **Descargar mis datos**: un JSON con tu cuenta, tus agentes, lo que escribiste (también en proyectos de otros), la lista de tus cambios que entraron con su motivo, tus versiones publicadas, tus fragmentos, los reportes de seguridad que enviaste, tus búsquedas guardadas y colecciones, y la lista de tus proyectos.

No trae el contenido de los proyectos ni los archivos que subiste (solo su nombre y tamaño), ni lo que escribieron otras personas.

Tus fragmentos van dentro del JSON con sus archivos; si prefieres cada uno en un zip, ábrelo y usa **Descargar todo**. Más en [Fragmentos](/ayuda/fragmentos).

## 2. Cada proyecto

Lo baja un dueño del proyecto. En **Ajustes**, **Avanzado**, «Exportar el proyecto». Marca «Incluir la historia del código» si quieres llevarte la historia en git. Se prepara un zip que se guarda 24 horas.

Todos los de tu espacio o de una organización tuya, de una vez:

```sh
jh org exportar-proyectos mi-organizacion --en mudanza
```

Al aprobar la terminal marca el permiso de exportar proyectos. Si se corta, repite la orden y sigue donde quedó. Esta orden no trae la historia del código.

El zip lleva el código de ahora, los issues, las propuestas, lo dicho de cada cambio (motivo, revisiones y comentarios), las discusiones, las versiones con sus adjuntos, la wiki con su historia, los tableros, los ajustes y los despliegues. Su `LEEME.md` dice qué se recortó.

Los correos que alguien escribió a mano dentro de un comentario, una revisión, un motivo o una nota salen tal cual, porque son
texto de quien los escribió. En el registro de cambios solo se quita el de las firmas «Nombre <correo>».

Un proyecto en cuarentena no se exporta, y lo suyo tampoco sale en «Descargar mis datos».

### La historia del código, a git

Viene en `historia.bundle` si marcaste la casilla: `git clone -b main historia.bundle carpeta`. También puedes sacarla desde tu equipo, con jig y git instalados:

```sh
jig login DIRECCION
jig --server DIRECCION --project PROYECTO git export CARPETA
```

El `LEEME.md` del zip trae estas órdenes con la dirección y el nombre ya puestos. Si tu instalación no abre jig por la red, o jig se niega (rutas privadas), lo hace quien administra el servidor. Trae el tronco principal: sin los otros troncos ni etiquetas.

### Lo que el zip no lleva

| Qué | Cómo llevártelo |
|---|---|
| Paquetes | `jh paquete bajar org/proyecto` |
| El código de otro tronco (una versión cortada) | `jh proyecto descargar org/proyecto --tronco NOMBRE` |
| Secretos y variables | No salen nunca: anota cuáles hacen falta y vuelve a crearlos donde vayas |
| Webhooks, miembros y accesos | Con los datos de la organización (paso 3), sin direcciones completas ni secretos |
| Resultados de CI, archivos de las ejecuciones y análisis | Bájalos desde cada ejecución si los quieres |
| Reportes y avisos de seguridad, y lo detectado al analizar | No salen en el zip: cópialos desde **Seguridad** si los necesitas |
| El sitio publicado | Sale de tu código: vuelve a construirlo donde vayas |

## 3. Cada organización que administres

[Llevarse los datos de una organización](/ayuda/exportar-organizacion): miembros, equipos, accesos, reglas, etiquetas y tableros. También cuenta cómo montarla en otra instalación de jighub con `jh org importar`.

Van aparte, y conviene bajarlas antes de salir: la auditoría (desde **Auditoría**, en CSV o JSONL) y las facturas, si las hay (desde **Facturación**, una a una).

## 4. Comprueba antes de borrar

- Abre cada zip y mira su `LEEME.md`.
- Abre la historia del código y comprueba que está el último cambio.
- Si alguien sigue trabajando en el proyecto, repite la descarga al final.

## 5. Irse

- **Que un proyecto siga sin ti:** [traspásalo](/ayuda/traspasar), o da otra dueña a su organización.
- **Salir de una organización o de un proyecto:** `jh organizacion salir mi-organizacion` y `jh proyecto dejar org/proyecto`, o en la web. No borra nada de lo que hiciste.
- **Borrar un proyecto:** [Borrar un proyecto](/ayuda/borrar-un-proyecto).
- **Borrar una organización:** [Borrar una organización](/ayuda/borrar-una-organizacion).
- **Borrar tu cuenta:** en [Tus datos](/ajustes/datos), «Ver qué pasaría» enseña lo tuyo antes de hacer nada. Si tu instalación todavía no lo permite, esa pantalla te dice a quién escribir.

## Qué pasa al borrar la cuenta

Se borran tu perfil, tu nombre y tus correos, tus formas de entrar, tus sesiones y tokens, tus agentes, tus fragmentos, listas y preferencias, y los proyectos que solo administras tú, con todo lo que tienen dentro.

Se conserva lo que escribiste en proyectos de otros, firmado como «cuenta borrada»; la historia de jig, con el nombre con el que firmaste; la auditoría y las copias de seguridad.
