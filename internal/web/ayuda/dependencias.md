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

## La lista de paquetes

Se filtra por nombre, ecosistema y archivo. **Declarada** es lo que pide cada manifiesto, tal como está escrito (`^1.2`, `>=2,<3`), y en cuál; **Versión** es la que usa el proyecto según su archivo de bloqueo. Un paquete «sin bloqueo» está pedido en un manifiesto pero en ningún archivo de bloqueo leído: no se sabe qué versión usa. Los manifiestos se leen al abrir la página (hasta 40 de 256 KiB). Desde la [terminal](/ayuda/terminal), `{{terminal}} dependencias paquetes org/proyecto`.

## Licencias

Cuando el archivo de bloqueo escribe la licencia de cada paquete, la lista la enseña y deja filtrar por ella, y el SBOM la lleva. Solo la escriben `package-lock.json` (versiones 2 y 3) y `composer.lock`. jighub no pregunta a ningún registro de fuera: «sin dato» no significa que el paquete no tenga licencia. Desde la [terminal](/ayuda/terminal), `{{terminal}} dependencias paquetes org/proyecto --licencia GPL` (`unknown`: los que no la dicen).

## Lo que un archivo no dice

No todos los formatos dicen qué dependencias son directas ni cuáles son de desarrollo. Cuando no lo dicen, jighub lo deja en blanco: un paquete sin la marca «indirecta» o «desarrollo» puede serlo igual. En «Archivos de bloqueo» sale qué no aclara cada uno.

- **Sin archivo de bloqueo** también se leen `build.gradle(.kts)`, el catálogo `*.versions.toml`, `.csproj`/`.fsproj`/`.vbproj`, `Directory.Packages.props`, `packages.config`, `Gemfile` y `composer.json`, pero solo lo que dice una **versión exacta**: con un rango (`^1.2`, `~> 3`, `1.+`) no se sabe qué se usa y no sale. Si al lado está su archivo de bloqueo, manda el bloqueo. No se ejecuta nada: una versión que sale de código no se ve.
- **`pom.xml`** solo trae las dependencias declaradas, no las que arrastran (las transitivas). Un fallo en una transitiva de Maven no aparecerá. Un `gradle.lockfile` sí las lista.
- **`Pipfile.lock` y los de Gradle** no dicen cuáles son directas.
- **Quién requiere a quién** depende del formato: si no lo registra, no hay cadena que mostrar.

## Avisos

jighub compara cada versión con la base de fallos OSV. Descarga entera la de cada ecosistema que usa algún proyecto (npm, Go, PyPI…) y compara aquí: los nombres de tus paquetes no salen de la instalación. Cada aviso trae la gravedad, desde qué `@N` jighub vio esa versión con el fallo, a qué versión subir y en qué archivo está. «Subir a» es la mayor de las versiones que arreglan los avisos abiertos de ese paquete; si alguno no tiene arreglo publicado, lo dice.

Los avisos los ven quienes pueden entrar cambios en el proyecto. No los ve quien solo lee, ni los visitantes de un proyecto público. Cuando aparece un aviso crítico o alto, quien mantiene el proyecto recibe una notificación.

Para arreglar uno, sube la versión y entra el cambio: el aviso se cierra solo. Si no hay que arreglarlo, quien mantiene puede **descartarlo** escribiendo el motivo. Queda en la lista de descartados, con quién lo hizo, y en la auditoría; se puede reabrir.

Si la página dice que un ecosistema aún no se ha revisado, que no salgan avisos de sus paquetes no significa nada. Pasa los primeros minutos después de que un proyecto lo estrene, mientras llega su base, y cuando la instalación tiene `JIGHUB_OSV=off`. La base de un ecosistema que ningún proyecto usa se quita a los siete días.

Un proyecto archivado no se recalcula: la página enseña lo último que se calculó y la fecha de la base de fallos con la que se comparó. Lo publicado después no se revisa.

## Al revisar un cambio

Si una propuesta toca un archivo de bloqueo, su página trae el panel **Dependencias**: al pulsar, dice qué paquetes añade, quita o cambia de versión y, si puedes entrar cambios, qué fallos conocidos trae y cuáles arregla. En un `@N`, el botón **Dependencias que cambia** hace lo mismo, y al comparar dos `@N`, **Dependencias que cambian** da todo lo que cambió entre ellos (útil para las notas de una versión). Desde la [terminal](/ayuda/terminal), `{{terminal}} dependencias revisar org/proyecto --propuesta N` (o `--cambio @N`, con `--desde @N` para un tramo). Es información para revisar: no impide unir.

## Quién depende de tu proyecto

En la página de dependencias, **Quién depende de este** enseña qué otros proyectos, de los que puedes ver, tienen en sus archivos de bloqueo lo que este publica, y en qué versión. Míralo antes de sacar una versión que rompa algo. Se compara por nombre, así que un paquete público puede llamarse igual. Desde la [terminal](/ayuda/terminal), `{{terminal}} dependencias dependientes org/proyecto`.

## De toda la organización

En la página de tu organización, **Avisos de dependencias** (`/orgs/ORG/dependencias`) junta los avisos abiertos de sus proyectos: cuántos tiene cada uno por gravedad y los más graves primero. Solo entran los proyectos en los que puedes entrar cambios; de los demás no sale nada, tampoco en las cifras. Desde la [terminal](/ayuda/terminal), `{{terminal}} dependencias ORG`; por la API, `GET /api/v1/orgs/{org}/dependency-alerts`, y en MCP, `dependencies` con solo la organización.

## Dónde se usa un paquete

En los avisos de dependencias de la organización, **Dónde se usa un paquete** (`/orgs/ORG/dependencias/uso`) busca un nombre exacto en los archivos de bloqueo de los proyectos que puedes leer y dice en cuáles está, en qué versión y en qué archivo. De los demás no sale nada. No cuenta lo que un manifiesto pide sin archivo de bloqueo. Desde la [terminal](/ayuda/terminal), `{{terminal}} dependencias uso ORG paquete`; por la API, `GET /api/v1/orgs/{org}/dependency-usage?name=`, y en MCP, `dependencies` con la organización y `package`.

## Mapa entre proyectos

En los avisos de dependencias de la organización, **Mapa entre proyectos** (`/orgs/ORG/dependencias/mapa`) dice quién usa a quién: qué proyecto toma un paquete o módulo que publica otro, con la versión que pide y los archivos que lo importan. Trae un dibujo (las flechas van de quien usa a lo que usa) y la misma información en tabla. Solo entran los proyectos que puedes leer, hasta 100; de los demás no sale nada.

- Se cruza por el nombre del paquete que declara cada manifiesto, así que un paquete público puede llamarse igual.
- Las importaciones se miran en Go, JavaScript y TypeScript, Python y Rust, hasta 60 archivos por proyecto. «Sin mirar» quiere decir que no se sabe, no que no se use.
- Se calcula al abrirlo leyendo los archivos: no se ejecuta nada ni se guarda. Lo que no quepa en los topes se dice arriba.

Desde la [terminal](/ayuda/terminal), `{{terminal}} dependencias mapa ORG`; por la API, `GET /api/v1/orgs/{org}/dependency-map`, y en MCP, `dependencies` con la organización y `map`.

## En qué orden entrar un cambio

En el mapa, **Orden para entrar un cambio** pone primero lo usado y después quien lo usa. Elige el proyecto donde empieza el cambio y salen él y todo lo que depende de él, directa o indirectamente; lo de un mismo paso puede ir a la vez. Si varios proyectos se usan en círculo salen juntos y marcados como ciclo: hay que entrarlos a la vez o romperlo. Es una sugerencia, no impide unir nada. Desde la [terminal](/ayuda/terminal), `{{terminal}} dependencias mapa ORG --desde proyecto`; por la API, `?from=proyecto`, y en MCP, `dependencies` con la organización, `map` y `from`.

## Versiones distintas

El mapa lista los paquetes que dos proyectos declaran de forma distinta, con lo que pide cada uno, la versión bloqueada si consta y el manifiesto. Se compara lo escrito: `^1.2` y `^1.4` salen como distintos aunque hoy bloqueen la misma versión. Los enlaces dentro del propio árbol (`workspace:`, rutas) no cuentan.

## SBOM

Los botones «SBOM SPDX» y «SBOM CycloneDX» descargan la lista de paquetes del tronco. No incluye los avisos. Lo puede descargar quien puede leer el código.

También se puede pedir el de un momento anterior: al final de la página, «SBOM de un @N anterior», y en la página de cada versión, «Dependencias de esta versión». Se arma al pedirlo leyendo los archivos como estaban, así que pide haber entrado. Si algún archivo no se pudo leer o algo queda fuera de los topes (50 archivos y 32 MiB), el documento lo dice dentro. Desde la [terminal](/ayuda/terminal), `{{terminal}} dependencias sbom org/proyecto --cambio @N` o `--version v1.0`; por la API, `…/dependencies/sbom?change=N` o `?release=v1.0`; en MCP, `dependencies` con `sbom` y `change` o `release`.

## Por API y para agentes

Todo está en la API (`/api/v1/projects/{org}/{project}/dependencies`, ver [la API](/ayuda/api)) y en el servidor MCP, con las herramientas `dependencies` y `triage_dependency_alert`. Valen los mismos permisos que en la web.

## Límites

Por proyecto: 50 archivos de bloqueo, 20 MiB por archivo, 20.000 paquetes, 100.000 relaciones entre ellos y 5.000 avisos abiertos (se quedan los más graves). Si algo queda fuera, la página lo dice. Las cadenas «llega por» se cuentan hasta 20 paquetes.

Si un archivo de bloqueo deja de poder leerse, se conserva la última lectura buena y sus avisos siguen abiertos.

## Lo que todavía no hace

No abre propuestas con la actualización, no busca licencias fuera de tus archivos ni impone cuáles se permiten, no analiza si tu código llama a la función afectada y no mira troncos distintos del principal.
