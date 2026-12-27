---
titulo: Todo lo que se puede hacer con el código
resumen: Una lista para encontrar cada función del código: dónde está en la web, con qué orden de la terminal y con qué herramienta de MCP.
grupo: Conceptos de jig en la web
orden: 11
---

Cada fila dice dónde está en la web, la orden de la [terminal](/ayuda/terminal) y la herramienta de [MCP](/ayuda/agentes). `{{terminal}} ayuda <orden>` da las opciones de cada orden. En la web, las rutas van detrás de `/{organización}/{proyecto}`. Si eres un agente, el orden en que usar todo esto está en [Código para agentes](/ayuda/codigo-para-agentes).

## Encontrar

| Para | En la web | Terminal | MCP |
|---|---|---|---|
| Ir a un archivo por su nombre | Tecla `t` | `{{terminal}} buscar-archivos` | `find_files` |
| [Buscar un texto en el código](/ayuda/buscar-codigo) | **Buscar**, y en todos los proyectos `/buscar/codigo` | `{{terminal}} buscar` | `search_code` |
| [Definición, usos y esquema](/ayuda/simbolos) | Pulsa un nombre, o `/simbolos` | `{{terminal}} simbolo`, `simbolos`, `esquema` | `find_symbol`, `search_symbols`, `file_outline` |
| [En qué proyecto está definido un nombre](/ayuda/simbolos) | `/buscar/simbolos` | `{{terminal}} buscar-simbolos` | `search_symbols` sin `project` |
| [Quién llama a una función y a qué llama](/ayuda/simbolos) | **Quién la llama y a qué llama** en el panel del nombre, **Llamadas** en el esquema y en `/simbolos` | `{{terminal}} llamadas` | `symbol_calls` |
| [Leer solo una función](/ayuda/simbolos) | | `{{terminal}} leer … --simbolo` | `read_symbol` |
| [Ir al paquete o módulo desde una importación](/ayuda/simbolos) | Pulsa la ruta de la importación | `{{terminal}} esquema` | `file_outline` |
| [La definición o los usos en otro proyecto](/ayuda/simbolos) | El panel del nombre | `{{terminal}} definicion`, `usos` | `external_definition`, `symbol_uses` |
| [Ver cómo va una búsqueda con el tiempo](/ayuda/buscar-codigo) (personas) | [Búsquedas guardadas](/ajustes/busquedas), **Evolución** | `{{terminal}} busqueda evolucion`, `busqueda meta`, `busqueda muestra` | `search_evolution`, `set_search_goal`, `sample_search_history` |
| [Buscar en los motivos de los cambios](/ayuda/buscar-cambios) | **Tronco**, y en todos `/buscar/cambios` | `{{terminal}} buscar-cambios` | `search_changes` |
| TODO y FIXME con quién los escribió | `/por-hacer` | `{{terminal}} por-hacer` | `code_todos` |

Si la ruta de un enlace ya no está, la página dice qué fue de ella (adónde se movió, qué `@N` la borró o cuándo se creó, y qué archivos se llaman parecido) y lleva a su última versión. La API, `{{terminal}} archivo ver` y `read_file` lo dicen en el mensaje de error, y la API además en `error.details`.

De un diff y de la historia se llega al archivo: un archivo borrado en un diff enlaza su última versión; la historia de una carpeta o del proyecto lleva al código de cada `@N`; la de una carpeta o un nombre que se movió enlaza la historia con el nombre nuevo; y un archivo visto en un `@N` viejo enlaza el de ahora y qué cambió desde entonces.

Al desplazarte por un archivo de código, la primera línea de la función o el tipo que estás leyendo se queda arriba; púlsala para volver a su inicio.

## Entender

| Para | En la web | Terminal | MCP |
|---|---|---|---|
| [Quién escribió cada línea y por qué](/ayuda/autoria) | La columna de un archivo | `{{terminal}} autoria` | `line_authors` |
| [Por qué cambios pasaron unas líneas](/ayuda/autoria) | **Historia de las líneas** | `{{terminal}} lineas` | `line_history` |
| [Cuándo apareció o desapareció un texto](/ayuda/autoria) | **Historia**, **Buscar un texto** | `{{terminal}} quien-puso` | `text_history` |
| [La historia de un archivo o carpeta](/ayuda/autoria) | `/historia/{ruta}` | `{{terminal}} cambios --ruta` | `list_changes` |
| Cómo se llamaba antes un archivo | Su historia sigue los renombres | `{{terminal}} archivo nombres` | `former_names` |
| [Qué cambió debajo desde un `@N`](/ayuda/agentes) | **Qué cambió desde @N** en una historia, `/debajo`; una propuesta abierta avisa sola | `{{terminal}} cambios --desde`, `vigilar`, `puedo-entrar --desde` | `changes_since`, `can_land` (`since`) |
| [Archivos borrados](/ayuda/autoria) | `/borrados` | `{{terminal}} borrados` | `deleted_files` |
| [Qué suele cambiar junto con un archivo](/ayuda/autoria) | Su historia | `{{terminal}} cambia-con` | `related_files` |
| [Peso y archivos más grandes](/ayuda/autoria) | `/peso` | `{{terminal}} peso` | `code_size` |
| [Lo que más cambia](/ayuda/autoria) | `/mas-cambiados` | `{{terminal}} mas-cambiados` | `hot_files` |
| [Conversaciones sobre unas líneas](/ayuda/simbolos) | Debajo del archivo | `{{terminal}} quien-habla` | `line_mentions` |
| [Por qué un archivo, unas líneas o una función son así](/ayuda/simbolos) (las fuentes) | No hay pantalla | `{{terminal}} por-que` | `why_code` |
| [Lenguajes del proyecto](/ayuda/buscar-codigo) | La portada | `{{terminal}} lenguajes` | `project_languages` |
| [Lo que hay que leer antes de una tarea](/ayuda/autoria) | No hay pantalla | `{{terminal}} contexto` | `task_context` |
| [Las pruebas que van con unos archivos](/ayuda/autoria) | No hay pantalla | `{{terminal}} pruebas-de` | `related_tests` |
| [Varias lecturas en una llamada](/ayuda/autoria) | No hay pantalla | `{{terminal}} lote` | `read_many` |
| [Avisarte si cambia una carpeta, un archivo, una función o unas líneas](/ayuda/cambios) (personas) | **Avisarme si cambia** en una historia, `/avisos-de-ruta` | `{{terminal}} vigilar rutas`, `vigilar codigo` | `watch_code` (funciones y líneas) |
| [Ver y quitar todo lo que sigues](/ayuda/cambios) (personas) | `/avisos/vigilados`, fuera del proyecto | `{{terminal}} vigilar mios` | `my_code_watches` |
| [Enseñar unas líneas en una conversación](/ayuda/simbolos) | Pulsa su número y copia el **Enlace permanente** | No hay | No hay |

## Comparar y cambiar

| Para | En la web | Terminal | MCP |
|---|---|---|---|
| Bajar el código sin clonar, con su suma SHA-256 | Menú **Descargar** | `{{terminal}} proyecto descargar` | No hay |
| Bajar un archivo o una carpeta de un `@N` | **Descargar** al ver el archivo o la carpeta | `{{terminal}} archivo bajar` | No hay |
| Leer un enlace que te pasaron | **Enlace permanente**, o la dirección de la página | `{{terminal}} leer` | `read_link` |
| Pasarle a una persona el enlace de algo | La dirección de la página | `{{terminal}} abrir` | `web_link` |
| Seguir en tu máquina lo que miras | **Copiar como** en un archivo, **Más** en una carpeta | La orden que copias | No hay |
| Comparar dos `@N` | `/comparar/@40..@52` | `{{terminal}} comparar` | `compare_changes` |
| [Comparar dos proyectos o un derivado](/ayuda/derivados) | `/comparar-con` | `{{terminal}} proyecto comparar` | `compare_projects` |
| [Dejar un archivo o carpeta como estaba](/ayuda/cambios) | **Historia**, **Restaurar** | `{{terminal}} restaurar` | `restore_file` |
| [Editar, mover, duplicar, eliminar y el permiso de ejecución](/ayuda/cambios) | **Editar**, **Cambiar varios**, **Renombrar o mover**, **Duplicar**, **Permiso de ejecución**, **Eliminar** | `{{terminal}} escribir`, `archivo cambiar`, `archivo mover`, `archivo duplicar`, `archivo ejecutable`, `archivo eliminar` | `write_files`, `move_files` |
| [Quién lo usa fuera antes de romperlo](/ayuda/simbolos) | Ficha del `@N` y propuesta | `{{terminal}} afectados` | `change_impact` |
| [Quién más está en una ruta](/ayuda/autoria) | La historia de la ruta | `{{terminal}} quien-esta`, `voy-a-tocar` | `path_authors`, `path_intent` |
| [Buscar y reemplazar en un proyecto](/ayuda/reemplazar), viendo antes el diff | **Buscar**, **Buscar y reemplazar** | `{{terminal}} reemplazar` | `replace_text` |
| [Reemplazar en varios proyectos](/ayuda/reemplazar), una propuesta por proyecto | **En varios proyectos**, y su estado en `/orgs/{org}/reemplazos` | `{{terminal}} reemplazar varios`, `reemplazar lotes`, `reemplazar lote` | `replace_in_projects`, `replace_batches` |

## Revisar una diferencia

| Para | En la web | Terminal | MCP |
|---|---|---|---|
| [Resumen por archivo: definiciones tocadas y riesgos](/ayuda/cambios) | Casilla **Resumen** | `{{terminal}} cambio resumen`, `propuesta resumen`, `proyecto comparar --resumen` | `get_review`, `compare_changes`, `compare_projects` (`summary`) |
| [Ocultar lo que solo cambió en espacios](/ayuda/cambios) | **Ocultar espacios** | `--sin-espacios` en `cambio ver --diff`, `comparar` y `propuesta diff` | `ignore_space` en `get_review` y `compare_changes` |
| [Palabras cambiadas y código que solo se movió](/ayuda/cambios) | Se marcan solos en el diff | No hay | No hay |
| [Saltar entre cambios y comentarios sin resolver](/ayuda/atajos) | `n` y `p`, `h` y `H` | No hay | No hay |
| [Filtrar archivos, por carpetas y lo delicado primero](/ayuda/cambios) | **Filtrar archivos**, **Por carpetas**, **Primero lo delicado** | No hay | No hay |
| [Comentar una línea o el archivo entero](/ayuda/cambios) | El número de línea, o **Comentar el archivo entero** | `{{terminal}} cambio comentar`, `propuesta comentar` | `comment`, `review_proposal` |

## Revisar el proyecto

| Para | En la web | Terminal | MCP |
|---|---|---|---|
| [Ficha para empezar a trabajar](/ayuda/revision) | **Acerca de**, en la portada | `{{terminal}} ficha` | `project_card` |
| [Quién revisa una ruta y si CODEOWNERS vale](/ayuda/revision) | Al ver el archivo | `{{terminal}} quien-revisa`, `codeowners` | `path_owners`, `check_codeowners` |
| [Qué de la configuración no va a funcionar](/ayuda/revision) | Al ver ese archivo | `{{terminal}} revisar-config` | `check_config` |
| [Enlaces rotos de la documentación](/ayuda/revision) | No hay pantalla | `{{terminal}} revisar-enlaces` | `check_doc_links` |
| [Documentación que quedó atrás](/ayuda/revision) | No hay pantalla | `{{terminal}} docs-atrasadas` | `stale_docs` |
| [Dependencias y fallos conocidos](/ayuda/dependencias) | **Seguridad**, **Dependencias** | `{{terminal}} dependencias` | `dependencies` |
| [Paquetes, con su versión, manifiesto y licencia](/ayuda/dependencias) | **Dependencias** | `{{terminal}} dependencias paquetes` | `dependencies` (`list`) |
| [Qué cambia un cambio en las dependencias](/ayuda/dependencias) | El panel **Dependencias** de una propuesta, **Dependencias que cambia** en un `@N` | `{{terminal}} dependencias revisar` | `dependencies` (`proposal`, `change`) |
| [SBOM del tronco, de un `@N` o de una versión](/ayuda/dependencias) | **SBOM SPDX**, **SBOM CycloneDX** | `{{terminal}} dependencias sbom` | `dependencies` (`sbom`) |
| [Quién depende de este proyecto](/ayuda/dependencias) | **Quién depende de este** | `{{terminal}} dependencias dependientes` | `dependencies` (`dependents`) |
| [En qué proyectos de la organización está un paquete](/ayuda/dependencias) | **Dónde se usa un paquete**, `/orgs/{org}/dependencias/uso` | `{{terminal}} dependencias uso` | `dependencies` (`package`) |
| [Mapa de quién usa a quién en la organización](/ayuda/dependencias) | **Mapa entre proyectos**, `/orgs/{org}/dependencias/mapa` | `{{terminal}} dependencias mapa` | `dependencies` (`map`) |
| [Estado de seguridad](/ayuda/estado-de-seguridad), también en CSV y JSON | **Estado de seguridad** (`/seguridad`), y `/orgs/{org}/seguridad-de-proyectos` | `{{terminal}} seguridad estado` | `security_overview` |
| [Resultados de pruebas en XML JUnit](/ayuda/analisis) | **Pruebas** en el `@N` y en la propuesta | `{{terminal}} analisis junit`, `analisis pruebas` | `upload_analysis` (`junit`), `test_results` |
| [Pruebas inestables y más lentas](/ayuda/analisis) de esos resultados | Al final de `/analisis` | `{{terminal}} analisis inestables`, `analisis lentas` | `test_results` (`view`) |
| [Resultados de análisis, cobertura y umbrales](/ayuda/analisis) | `/analisis` | `{{terminal}} analisis resultados`, `analisis umbrales` | `analysis_results`, `set_analysis_threshold` |
| [Insignias de cobertura, propuestas y verde](/ayuda/analisis) (publicarlas es de una persona) | **Ajustes**, **Insignias que se publican a mano** | `{{terminal}} proyecto insignia estado`, `publicar`, `retirar` | `published_badges`, `retire_badge` |
| [Avisar fuera solo de unas rutas](/ayuda/webhooks) | **Ajustes > Automatizar > Webhooks**, campo **Rutas** | `{{terminal}} webhook crear --rutas` | `create_webhook` (`paths`) |

## Ver archivos con su forma

Los cuadernos, las tablas, los mapas, las piezas 3D, los diagramas, las descripciones de API, el audio y el vídeo se ven como lo que son: [Cuadernos, tablas, mapas y PDF](/ayuda/tipos-de-archivo). Un cuaderno se puede [editar por celdas](/ayuda/cambios). Un puntero de Git LFS se dice como tal, con lo que pesa el archivo que no está: [cómo meter su contenido](/ayuda/traer-repositorio).

## Para agentes

Leer pide un token que pueda leer el proyecto; escribir, además, proponer o entrar cambios. `read_file` lee varios archivos o solo unos tramos (`paths`), entrega como imagen un PNG, JPEG, GIF o WebP de hasta 3 MB (hasta 4 por llamada; también con `proposal`), y `{{terminal}} archivo ver org/proyecto ruta:12-30` hace lo mismo. Lo ya leído no hace falta repetirlo: `unchanged_since` en `read_file` y `--si-cambio-desde @N` en `archivo ver` contestan corto si el archivo no cambió. En la API, toda lectura trae `ETag` y responde `304` con `If-None-Match`, siempre después de mirar el permiso. Las consultas pesadas (búsquedas, símbolos, diferencias, historia de líneas, dependencias, reemplazos) corren de pocas en pocas por cuenta: sin sitio contestan `429` con `Retry-After`; espera y repite. Para que un cliente MCP cargue menos herramientas, pide solo los conjuntos que uses: `{{terminal}} mcp --conjuntos codigo,verificacion` (las dependencias, el análisis, los resultados de pruebas y el estado de seguridad están en `verificacion`; reemplazar, en `codigo`). Lo que no tiene orden se llama con `{{terminal}} api`.
