---
titulo: Moverse por el código
resumen: Pulsar un nombre para ir a su definición, ver dónde se usa y por qué cambió, y buscar símbolos.
grupo: Conceptos de jig en la web
orden: 18
---

jighub lee las funciones, métodos, tipos y constantes del código de un proyecto y los enlaza. Entiende **Go, TypeScript, JavaScript, Python y Rust**, y con menos detalle Ruby, C, C++, Java, Kotlin, Swift, PHP, shell y templ.

## Pulsar un nombre

En la página de un archivo y en la pestaña **Archivos** de un cambio, los nombres que tienen definición en el proyecto se pueden pulsar. Se abre un panel con:

- **La definición**, o las **candidatas** si hay varias con ese nombre. jighub compara nombres, no tipos: no elige por ti. Van primero las del mismo archivo, después las de la misma carpeta.
- **Por qué cambió por última vez**: el `@N` más reciente que escribió alguna de sus líneas, quién y con qué motivo. Si solo borró líneas, no cuenta. Cuando no se puede saber, se enseña el último cambio del archivo y se dice así.
- **Dónde se usa**: las líneas donde aparece la palabra completa, fuera de comentarios y cadenas, con el último cambio de cada archivo.

Con el teclado: elige una línea (foco en su número, o las flechas dentro de un diff) y pulsa `.` para ver sus nombres. `Esc` cierra el panel.

## Esquema y búsqueda

- El botón **Símbolos** de un archivo lista sus funciones y tipos; escribe para filtrar.
- `/{organización}/{proyecto}/simbolos` busca por nombre en todo el proyecto, en cualquier `@N`. En la paleta (`Ctrl+K` o `⌘K`), `#nombre`.

## Citar líneas

En la vista de un archivo, pulsa un número de línea (`Mayús` para un rango). Aparecen **Enlace permanente**, **Copiar líneas** y **Abrir issue**, que lleva el enlace ya escrito.

Un enlace permanente a líneas pegado solo en un issue, un comentario, una propuesta o la wiki enseña debajo esas líneas, hasta 30. Cada persona ve lo que sus permisos le dejan: quien no puede leer el proyecto ve solo el enlace. El código no se copia al texto ni sale en correos, avisos o la API, y las claves reconocidas salen tapadas. Un enlace sin `@N` no se cita, porque su contenido cambia.

## Para agentes y programas

En la API: `…/symbols?q=`, `…/symbols/definition?name=` y `…/symbols/outline?path=`. En el [servidor MCP](/ayuda/api), las herramientas `find_symbol` y `file_outline`: dicen dónde está cada cosa y por qué cambió sin leer archivos enteros.

## Qué no está

- El índice se pone al día en segundo plano, y solo con lo que cambia en cada `@N`. Si todavía le faltan archivos, la página lo dice.
- No se indexan archivos de más de 1 MiB, minificados, binarios, dependencias ni compilados. Un archivo con muchísimos símbolos se indexa en parte, y un proyecto muy grande tiene un tope: en los dos casos se dice cuántos quedan fuera.
- No sigue importaciones ni librerías externas, y no renombra.
- Solo el tronco principal; las propuestas todavía no.
- Sin cuenta, en un proyecto público, estas consultas hacen la misma cola que la búsqueda de texto.

Relacionado: [Código, historia y autoría por línea](/ayuda/autoria), [API](/ayuda/api), [Atajos de teclado](/ayuda/atajos).
