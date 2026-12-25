---
titulo: Buscar y reemplazar en un proyecto
resumen: Cambiar un texto en muchos archivos a la vez, viendo antes el diff, y que entre como un solo cambio o una sola propuesta.
grupo: Conceptos de jig en la web
orden: 19
---

En un proyecto, **Buscar y reemplazar** (desde la página de Buscar) cambia un texto en todos los archivos donde aparece. Sirve para renombrar una función, cambiar una dirección o quitar una línea repetida sin clonar nada.

Primero se mira y después se escribe:

1. Escribe qué buscar y con qué reemplazarlo. Sin nada en «Reemplazar con», el texto se quita.
2. **Ver qué cambiaría** enseña cada archivo con sus líneas antes y después, calculado sobre un `@N` concreto. No escribe nada.
3. Desmarca lo que no quieras, escribe el motivo y confirma.

Entra **un solo cambio** con todos los archivos marcados, o no entra nada.

## Qué busca

Por omisión, el texto tal cual, línea por línea. Distingue mayúsculas salvo que marques «No distinguir mayúsculas»; «Solo palabras enteras» deja fuera `NewClientPool` cuando buscas `NewClient`. Los saltos de línea y el permiso de ejecución de cada archivo se conservan.

### Comodines y expresiones regulares

- **Con comodines**, cada `*` es cualquier texto de la misma línea, lo más corto posible: `log.Printf(*)` encuentra cada llamada. El patrón empieza y acaba con texto, sin `**`, con hasta 8 `*`.
- **Expresión regular** (RE2), solo donde la instalación las tiene encendidas: `^` y `$` son el principio y el final de la línea.

En los dos, «Reemplazar con» puede usar `$1` a `$9` (lo que casó cada `*` o cada paréntesis, hasta 20 veces) y `$$` para un `$`; cualquier otro `$` se queda como está. Una coincidencia en una línea de más de 16 KiB no se cambia con un patrón, y la página nombra el archivo. En `jh`, `--comodines` o `--regex`; en la API y MCP, el parámetro `mode`.

«Solo en» y «Sin mirar» acotan por ruta: `src/**`, `*.go` (cualquier carpeta) o `docs/`.

No se cambian los binarios, los archivos de más de 1 MiB, los que no están en UTF-8 (por ejemplo latin1), `jig.toml` ni lo que jig no deja escribir. La vista previa (en la web, `jh`, la API y MCP) nombra los que no están en UTF-8 y los demás que se salta, hasta 100, y dice cuántos más hay; los binarios solo se cuentan. Para cambiar un archivo que no está en UTF-8, hazlo desde una carpeta de jig.

## En varios proyectos

Desde la misma página, **En varios proyectos** (`/orgs/{org}/reemplazar`) hace el reemplazo en hasta 20 proyectos de la organización en los que puedes escribir:

1. Escribe qué buscar y marca los proyectos.
2. **Ver qué cambiaría** dice cuántas coincidencias hay en cada uno y sobre qué `@N`; «Ver el diff» abre el detalle del proyecto.
3. **Proponer en cada proyecto** abre una propuesta por proyecto marcado. Nada entra directo al tronco, aunque puedas.

Cada propuesta se revisa y se une como cualquier otra. El estado de todas está en **Lotes de reemplazo** (`/orgs/{org}/reemplazos`); solo salen los proyectos que puedes leer, y los que no llegaron a tener propuesta, solo a quien puede escribir en ellos. Lo que falla en un proyecto (un archivo que parece guardar un secreto, un archivo que se movió) no corta los demás y queda dicho con su motivo. Un lote suma como mucho 1 000 archivos.

Por la API: `GET` y `POST /api/v1/orgs/{org}/replace` y `GET /api/v1/orgs/{org}/replacements`. Por MCP: `replace_in_projects` y `replace_batches`. Por `jh`: `jh reemplazar varios`, `jh reemplazar lotes` y `jh reemplazar lote`.

## Quién puede y qué se comprueba

Hace falta poder proponer en el proyecto. Al escribir se comprueba lo mismo que con cualquier otro envío:

- Si puedes entrar al tronco, entra; si no, o si eliges «Proponer para revisión», queda como [propuesta](/ayuda/revision).
- Una zona protegida lo retiene hasta que lo aprueben ([Revisión y aprobaciones](/ayuda/revision)).
- Si el proyecto tiene reglas `[scan]`, un archivo que parece guardar un secreto puede tener que confirmarse por su ruta.
- Si alguno de los archivos cambió en el tronco después del `@N` que viste, no se escribe nada: vuelve a mirar.

## Hasta dónde

Un envío tiene un tope de archivos y de bytes, el mismo que un land o una propuesta. Además se leen como mucho 3 000 archivos, 64 MiB y 30 segundos, y gasta del mismo cupo de tiempo que buscar. Si no cabe todo, la página lo dice y no deja aplicar una lista a medias: acota con «Solo en».

## Por la API, MCP y `jh`

- API: `GET /api/v1/projects/{org}/{proyecto}/replace?find=…&with=…` mira y `POST` a la misma ruta escribe, con el `base_tx` que dio la vista previa.
- MCP: `replace_text`, sin `apply` para mirar y con `apply` y `base` para escribir.
- `jh`: `jh reemplazar org/proyecto viejo nuevo`, y la misma orden con `--aplicar --base @N`.
