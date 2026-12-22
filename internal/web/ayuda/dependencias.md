---
titulo: Dependencias y fallos conocidos
resumen: Qué lee jighub de tus archivos de bloqueo, quién ve los avisos de fallos y cómo descargar el SBOM.
grupo: Conceptos de jig en la web
orden: 17
---

En «Seguridad», «Dependencias», cada proyecto enseña los paquetes que declaran sus archivos de bloqueo y los fallos conocidos en las versiones que usa. jighub lee los archivos; no instala ni ejecuta nada del proyecto.

## Qué se lee

`package-lock.json`, `npm-shrinkwrap.json`, `pnpm-lock.yaml`, `yarn.lock`, `go.mod`, `Cargo.lock`, `poetry.lock`, `uv.lock`, `Pipfile.lock`, `requirements*.txt`, `Gemfile.lock`, `pom.xml`, `*gradle.lockfile`, `composer.lock` y `packages.lock.json`. No se leen los que estén en carpetas de dependencias instaladas, cachés o datos de prueba (`node_modules`, `vendor`, `.venv`, `testdata` y parecidas).

Solo se mira el tronco principal. Se recalcula en segundo plano cuando entra un cambio que toca uno de estos archivos y cuando se actualiza la base de fallos.

## Lo que un archivo no dice

No todos los formatos dicen qué dependencias son directas ni cuáles son de desarrollo. Cuando no lo dicen, jighub lo deja en blanco: un paquete sin la marca «indirecta» o «desarrollo» puede serlo igual. En «Archivos de bloqueo» sale qué no aclara cada uno.

- **`pom.xml`** solo trae las dependencias declaradas, no las que arrastran (las transitivas). Un fallo en una transitiva de Maven no aparecerá. Un `gradle.lockfile` sí las lista.
- **`Pipfile.lock` y los de Gradle** no dicen cuáles son directas.
- **Quién requiere a quién** depende del formato: si no lo registra, no hay cadena que mostrar.

## Avisos

jighub compara cada versión con la base de fallos OSV. Descarga la base entera y compara aquí: los nombres de tus paquetes no salen de la instalación. Cada aviso trae la gravedad, desde qué `@N` jighub vio esa versión con el fallo, a qué versión subir y en qué archivo está. «Subir a» es la mayor de las versiones que arreglan los avisos abiertos de ese paquete; si alguno no tiene arreglo publicado, lo dice.

Los avisos los ven quienes pueden entrar cambios en el proyecto. No los ve quien solo lee, ni los visitantes de un proyecto público. Cuando aparece un aviso crítico o alto, quien mantiene el proyecto recibe una notificación.

Para arreglar uno, sube la versión y entra el cambio: el aviso se cierra solo. Si no hay que arreglarlo, quien mantiene puede **descartarlo** escribiendo el motivo. Queda en la lista de descartados, con quién lo hizo, y en la auditoría; se puede reabrir.

Si la página dice que no hay base de fallos, que no salgan avisos no significa nada. Pasa antes de la primera descarga y cuando la instalación tiene `JIGHUB_OSV=off`.

## SBOM

Los botones «SBOM SPDX» y «SBOM CycloneDX» descargan la lista de paquetes. No incluye los avisos. Lo puede descargar quien puede leer el código.

## Por API y para agentes

Todo está en la API (`/api/v1/projects/{org}/{project}/dependencies`, ver [la API](/ayuda/api)) y en el servidor MCP, con las herramientas `dependencies` y `triage_dependency_alert`. Valen los mismos permisos que en la web.

## Límites

Por proyecto: 50 archivos de bloqueo, 20 MiB por archivo, 20.000 paquetes, 100.000 relaciones entre ellos y 5.000 avisos abiertos (se quedan los más graves). Si algo queda fuera, la página lo dice. Las cadenas «llega por» se cuentan hasta 20 paquetes.

Si un archivo de bloqueo deja de poder leerse, se conserva la última lectura buena y sus avisos siguen abiertos.

## Lo que todavía no hace

No abre propuestas con la actualización, no mira licencias, no analiza si tu código llama a la función afectada y no mira troncos distintos del principal.
