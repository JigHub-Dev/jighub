---
titulo: Moverse por el código
resumen: Pulsar un nombre para ir a su definición, ver dónde se usa y por qué cambió, y buscar símbolos.
grupo: Conceptos de jig en la web
orden: 18
---

jighub lee las funciones, métodos, tipos y constantes del código de un proyecto y los enlaza. Entiende **Go, TypeScript, JavaScript, Python y Rust**, y con menos detalle Ruby, C, C#, C++, Java, Kotlin, Swift, PHP, shell y templ. Los usos y las definiciones **en otros proyectos** se miran en todos menos shell; los `.templ` cuentan como Go.

## Pulsar un nombre

En la página de un archivo y en la pestaña **Archivos** de un cambio, los nombres que tienen definición en el proyecto se pueden pulsar. Se abre un panel con:

- **La definición**, o las **candidatas** si hay varias con ese nombre. jighub compara nombres y no elige por ti: enseña todas. Van primero las del mismo archivo, después lo que ese archivo importa por su nombre, las de su carpeta y los módulos que importa.
- **El método de ese valor**: al pulsar `Buscar` en `repo.Buscar()`, si el archivo dice de qué tipo es `repo`, las definiciones de ese tipo van delante. Salen como «por el tipo de repo» cuando el tipo está escrito (en Go, o `self` y `this` dentro de su clase) y como «posible» cuando solo se deduce. Con varias llamadas en cadena (`a.b.Buscar()`, `f().Buscar()`) no se deduce nada.
- **Por qué cambió por última vez**: el `@N` más reciente que escribió alguna de sus líneas, quién y con qué motivo. Si solo borró líneas, no cuenta. Cuando no se puede saber, se enseña el último cambio del archivo y se dice así.
- **Dónde se usa**: las líneas donde aparece la palabra completa, fuera de comentarios y cadenas, con el último cambio de cada archivo.

Con el teclado: elige una línea (foco en su número, o las flechas dentro de un diff) y pulsa `.` para ver sus nombres. `Esc` cierra el panel.

## Esquema y búsqueda

- El botón **Símbolos** de un archivo lista sus funciones y tipos; escribe para filtrar.
- `/{organización}/{proyecto}/simbolos` busca por nombre en todo el proyecto, en cualquier `@N`. En un tronco de versión, `?tronco=v1`: la primera vez lee su código y puede tardar unos segundos; si falta algo por leer, la página lo dice. En la paleta (`Ctrl+K` o `⌘K`), `#nombre`.
- ¿No sabes en qué proyecto está? [`/buscar/simbolos`](/buscar/simbolos) busca el nombre en **todos los proyectos que puedes leer**, también los públicos en los que no estás (también `símbolo:Nombre` en Buscar código). Los públicos que solo lees porque lo son no entran: se cuentan y se buscan dentro de cada uno. En la terminal, `{{terminal}} buscar-simbolos Nombre`; un agente, `search_symbols` sin `project`; en la API, `GET /api/v1/search/symbols?q=`.

## Quién la llama y a qué llama

Para una función o un método, jighub da **un nivel** de su jerarquía de llamadas dentro del proyecto: las definiciones que la llaman, o las que ella llama, con las líneas. Para seguir subiendo o bajando se pregunta otra vez por una de ellas. En la web, **Quién la llama y a qué llama** en el panel del nombre, o **Llamadas** en el esquema y en `/simbolos`; cada entrada se despliega para seguir. En la terminal, `{{terminal}} llamadas equipo/proyecto Abrir` (quién la llama) y `--a-que`; un agente, con `symbol_calls`. Si hay varias definiciones con ese nombre, se elige con `--ruta` y `--linea`; `--cambio @N` y `--tronco v1` miran otro punto del código.

Cada entrada es **segura** o **posible**, y la posible dice por qué. No hay compilador: se miran las importaciones, el paquete en Go y el tipo del valor cuando está a la vista en el archivo. Un método llamado sobre un valor de tipo desconocido, una interfaz, algo heredado, dos definiciones con el mismo nombre o un índice a medias dejan «posible». Lo que seguro es otra cosa no sale. En JavaScript y TypeScript, lo importado por un alias de tu `tsconfig.json` o `jsconfig.json` cuenta como una ruta relativa: en las llamadas y, con varias definiciones de un nombre, para poner primero la que importa el archivo.

No sale quien pasa la función como valor sin llamarla (ahí sirven los usos), lo que se llama por reflexión o por su nombre en un texto ni, en Python, JavaScript y demás, los decoradores sin paréntesis. Los usos desde otros proyectos van aparte.

Se miran hasta 40 archivos que nombran la función y salen hasta 60 entradas, con 5 líneas de cada una; si queda algo sin mirar o no dio tiempo, se dice que la lista no está completa.

## Leer solo una función

`{{terminal}} leer equipo/proyecto src/a.go --simbolo Abrir` (o `Server.Abrir`, con `--numeros`), `read_symbol` para un agente o `…/symbols/source?path=&name=` en la API devuelven solo esa definición con el comentario que la precede y sus líneas: gasta mucho menos que leer el archivo. Con varias del mismo nombre salen hasta 5 (acota con `Tipo.` o con la línea), y lo que pase de 64 KiB se corta y se dice; de un archivo de más de 1 MiB no se lee por nombre.

A diferencia de leer el archivo, las claves que jighub reconoce salen tapadas (`••••••`), sin cambiar el número de líneas: si vas a editar esas líneas, no copies la marca.

## Ir al paquete o módulo

En la vista de un archivo, la ruta escrita en una importación que trae algo **del mismo proyecto** se puede pulsar y lleva a su carpeta o a su archivo. El panel **Símbolos** las junta en «Importa de este proyecto». Se entienden Go y templ (por el `go.mod` más cercano), en JavaScript y TypeScript las rutas relativas y los alias de tu `tsconfig.json` o `jsconfig.json` (`paths` y `baseUrl`, como `@/componentes/Boton`), los módulos de Python, `import` de Java y Kotlin, `#include` de C y C++, `mod` y `use crate::` de Rust, `require` de Ruby y de PHP y los módulos de `Sources/` en Swift. Lo que no está en el proyecto (bibliotecas, otros proyectos) se queda como texto; en la pestaña Archivos de un cambio y en las propuestas tampoco se enlaza. En la terminal, `{{terminal}} esquema`; un agente, con `file_outline`.

## Ir a la definición en otro proyecto

Con sesión, los nombres que un archivo **importa de otro sitio** también se pulsan (Go, TypeScript, JavaScript, Python, Rust, Java, Kotlin, C#, Ruby, PHP, C, C++ y Swift), aunque no estén definidos en el proyecto. El panel busca su definición en los proyectos que puedes ver y la enseña con su firma, su último cambio y lo que hay que importar. Desde ahí, **Usos en otros proyectos** devuelve quién la usa, incluido el archivo del que venías.

- **Seguro**: el archivo importa el módulo que publica ese nombre, su proyecto declara la dependencia y solo un proyecto a tu alcance lo publica.
- **Posible**: falta algo, y se dice qué. Si dos proyectos publican el mismo módulo, salen los dos como posibles.

Se mira la punta de cada proyecto, no la versión que de verdad se compila. Los proyectos que no puedes ver no aparecen ni cuentan. Las bibliotecas propias del lenguaje y las dependencias que no están en jighub no tienen adónde llevar. Gasta lo mismo que una búsqueda de texto, y solo cuando pulsas un nombre importado.

## Quién lo usa desde otros proyectos

Con sesión, cada definición del panel y de la página de símbolos tiene **Usos en otros proyectos** (Go, TypeScript, JavaScript, Python, Rust, Java, Kotlin, C#, Ruby, PHP, C, C++ y Swift). Antes de cambiar o quitar algo público, mira ahí quién depende de ello. Solo se miran los proyectos que puedes ver: los demás no aparecen ni cuentan.

jighub no compila nada: lee los manifiestos (`go.mod`, `package.json`, `Cargo.toml`, `pyproject.toml`, `requirements.txt`, `pom.xml`, `build.gradle`, `.csproj`, `Gemfile`, `.gemspec`, `composer.json`, `vcpkg.json`, `conanfile`, `CMakeLists.txt`, `Package.swift`) y las importaciones. Cada archivo sale como:

- **Seguro**: el proyecto declara la dependencia y el archivo importa el módulo que publica ese nombre.
- **Posible**: falta algo, y se dice qué. Por ejemplo, es un método (sin tipos no se sabe sobre qué valor se llama), no hay dependencia declarada, se importa otra subruta o con `*`.

El mismo nombre sin ninguna importación del paquete no sale. Si algo no se puede importar desde fuera (no exportado, `package main`, sin `pub`), la página lo dice. Para lo que no se analiza, o para dar con el texto sin más, está la [búsqueda de código en todos los proyectos](/ayuda/buscar-codigo).

En varios lenguajes una importación trae un paquete o una cabecera entera, así que lo seguro pide algo más: en **C#** y **Swift**, que sea el único espacio o módulo ajeno que importa el archivo, o que lo escriba calificado; en **Ruby**, un `require` de la gema o un módulo con su nombre; en **C y C++**, incluir la cabecera por una ruta con carpeta (si llega a través de otra cabecera, la del proyecto o una tuya, es «posible»). En **Java** y **Kotlin**, la importación con el nombre completo.

Puede faltar algún uso: el valor por omisión de un módulo JavaScript importado con otro nombre, un método sobre un valor recibido sin importar su paquete, lo que un paquete reexporta con otro nombre y los archivos aún sin indexar. Se miran como mucho 40 archivos con ese nombre por proyecto y 50 proyectos por tanda, y gasta lo mismo que una búsqueda de texto.

## Avisos a quien se ve afectado

Al abrirse una propuesta de quien puede unir cambios en su proyecto, jighub busca quién usa en otros proyectos lo que quita o cambia. A quien mantiene cada uno le queda un aviso en **Para mirar** (y en los resúmenes), uno por propuesta y proyecto. Hay que poder leer los dos proyectos. Se apaga en los ajustes de avisos, o con «Silencio» en el proyecto. Es informativo: no bloquea la unión, y solo mira lo que quien propone puede leer.

## Quién se ve afectado fuera

En la ficha de un cambio (`@N`) y en una propuesta abierta, **Quién lo usa fuera** responde a «¿a quién rompo?». Compara cada archivo de código antes y después y toma las definiciones públicas **quitadas**, **movidas**, con **otra firma** o **cambiadas por dentro**, y enseña qué proyectos de los que puedes ver las importan, con sus líneas. Las reglas de **seguro** y **posible** son las de los usos.

Lo que solo se añade no sale: nadie lo usa todavía. Mover una función dentro de su archivo, o a otro del mismo paquete de Go, no cuenta. No se compila: un cambio «por dentro» puede no romper nada. Se miran como mucho 30 archivos y 8 definiciones por cambio; si algo queda fuera, la página lo dice.

Además, al quedar abierta una propuesta, quien mantiene un proyecto que usa algo que cambia recibe un aviso de resumen (si quien propone puede entrar cambios en su proyecto, y solo lo ve quien puede leer los dos). Se apaga en [tus ajustes de avisos](/ajustes/avisos) o con `{{terminal}} avisos ajustar --afectados no`.

## Citar líneas

**Copiar contenido**, sobre un archivo de texto en UTF-8 de hasta 1 MiB, lo copia entero sin elegir líneas.

Los tabuladores ocupan lo que diga el `.editorconfig` del proyecto, y 4 columnas si no dice nada. Con `?ts=8` (de 1 a 8) al final de la dirección mandas tú.

En la vista de un archivo, pulsa un número de línea (`Mayús` para un rango). Aparecen **Enlace permanente**, **Copiar líneas**, **Abrir issue** y, con las discusiones encendidas, **Abrir discusión**; las dos últimas llevan el enlace ya escrito.

## Quién habla de este código

Debajo de un archivo de texto aparecen los issues, propuestas y discusiones **abiertos** que enlazan alguna de sus líneas, y los comentarios **sin resolver** hechos en el diff de un cambio que ya entró, con dónde están hoy (aunque el archivo haya cambiado desde que se escribió el enlace). Con líneas elegidas se marcan los que las tocan. Se buscan los enlaces a `…/archivo/…#L…`: lo que hable del código sin enlazarlo no sale.

En la terminal, `jh quien-habla org/proyecto ruta --lineas 12-30`; un agente, con `line_mentions`; por la API, `GET /api/v1/projects/{org}/{project}/line-mentions?path=…&lines=12-30`.

Un enlace permanente a líneas pegado solo en un issue, un comentario, una propuesta o la wiki enseña debajo esas líneas, hasta 30. Cada persona ve lo que sus permisos le dejan: quien no puede leer el proyecto ve solo el enlace. El código no se copia al texto ni sale en correos, avisos o la API, y las claves reconocidas salen tapadas. Un enlace sin `@N` no se cita, porque su contenido cambia. Si lo pegas suelto en un issue, un comentario, una propuesta, una discusión o la wiki, al guardar se le pone el `@N` de ese momento.

Si el archivo se renombró, salen también las que lo citan por su nombre anterior, mientras esas líneas sigan en él.

## Para agentes y programas

En la API: `…/symbols/calls?name=` (con `direction=callees`), `…/symbols/source?path=&name=`, `…/symbols?q=`, `…/symbols/definition?name=` (con `path` y `line` para el método de un valor) y `…/symbols/outline?path=`; con `trunk=v1` miran un tronco de versión (MCP `trunk`, `{{terminal}} simbolos|simbolo|esquema --tronco v1`). En el [servidor MCP](/ayuda/api), las herramientas `find_symbol` y `file_outline` dicen dónde está cada cosa y por qué cambió sin leer archivos enteros; `symbol_calls` da quién llama a una función o a qué llama (`{{terminal}} llamadas`), y `read_symbol`, solo su texto (`{{terminal}} leer … --simbolo`). Los usos desde otros proyectos son `GET /api/v1/search/uses?project=&name=&path=`, la herramienta `symbol_uses` y `{{terminal}} usos ORG/PROYECTO NOMBRE`; solo alcanzan lo que alcanza el token. La definición en otro proyecto de un nombre importado es `GET /api/v1/search/definition?project=&path=&name=&line=`, la herramienta `external_definition` y, en el [programa de terminal](/ayuda/terminal), `{{terminal}} definicion ORG/PROYECTO ARCHIVO NOMBRE`. Los afectados por un cambio son `GET /api/v1/search/impact?project=&change=` (o `&proposal=`), la herramienta `change_impact` y `{{terminal}} afectados ORG/PROYECTO --cambio @N`. En una propuesta abierta, el panel «Afectados fuera» de «Resumen» lo mira al pulsar el botón, sin salir de la página; al verla desde la terminal se añade con `{{terminal}} propuesta ver ORG/PROYECTO N --afectados`, y en MCP con `impact` en `get_review`.

## Qué no está

- El índice se pone al día en segundo plano, y solo con lo que cambia en cada `@N`. Si todavía le faltan archivos, la página lo dice.
- No se indexan archivos de más de 1 MiB, minificados, binarios, dependencias ni compilados. Un archivo con muchísimos símbolos se indexa en parte, y un proyecto muy grande tiene un tope: en los dos casos se dice cuántos quedan fuera.
- Dentro del proyecto las importaciones y el tipo del valor solo ordenan las candidatas. El tipo se deduce con el archivo que miras: no se siguen herencias ni tipos declarados en otros archivos, y en la pestaña Archivos de un cambio no se mira. No sigue librerías que no estén en jighub y no renombra.
- En las propuestas todavía no se pulsan los nombres. En un tronco de versión hay página de símbolos (`/simbolos?tronco=v1`) y, con sesión, se pulsan en la vista de archivo; en sus diffs, no.
- Sin cuenta, en un proyecto público, estas consultas hacen la misma cola que la búsqueda de texto.

Relacionado: [Código, historia y autoría por línea](/ayuda/autoria), [API](/ayuda/api), [Atajos de teclado](/ayuda/atajos).
