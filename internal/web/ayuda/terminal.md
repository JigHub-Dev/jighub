---
titulo: jighub desde la terminal
resumen: Issues, propuestas, revisión, avisos y versiones sin abrir el navegador.
grupo: Empezar
orden: 40
---

`{{terminal}}` es el programa de terminal de jighub. Habla con la misma API que cualquier cliente, así que puede lo que tú puedes y sigue las mismas reglas que la web. No es `jig`: `jig` es el control de versiones y `{{terminal}}` es lo que pasa alrededor de él. El nombre es provisional.

## Conseguirlo

Si tu instalación lo reparte, se pone con su dirección en lugar de `jighub.ejemplo.com`:

```sh
curl -fsSL https://jighub.ejemplo.com/jh/install.sh | sh
```

Deja `{{terminal}}` en `~/.local/bin`, sin sudo; si esa carpeta no está en tu `PATH`, el instalador dice la línea que falta. Se actualiza con `{{terminal}} actualizar`. Es para macOS y Linux; en Windows, dentro de WSL2 (`wsl --install`).

Si esa dirección contesta 404, tu instalación no lo reparte: se compila desde el código de jighub, que es público, con Go y un compilador de C:

```sh
git clone https://github.com/jighub-dev/jighub
cd jighub
bash scripts/generar.sh go
go build -o {{terminal}} ./cmd/terminal
```

Deja el archivo en una carpeta de tu `PATH`.

Para completar órdenes y opciones con el tabulador, añade a tu `~/.zshrc` la línea `source <({{terminal}} completar zsh)` (en bash, `source <({{terminal}} completar bash)` en `~/.bashrc`; con el bash 3.2 que trae macOS esa forma no carga nada, y no avisa: pon `eval "$({{terminal}} completar bash)"` en `~/.bash_profile`; en fish, `{{terminal}} completar fish > ~/.config/fish/completions/{{terminal}}.fish`).

Para no escribir el proyecto en cada orden, pon `JH_PROYECTO=organización/proyecto` en el entorno: vale en las órdenes que empiezan por él (`{{terminal}} issues`, `{{terminal}} issue ver 12`), y lo que escribas manda. `{{terminal}} propuesta` a secas enseña las órdenes de ese grupo.

### Sin escribir el proyecto en una carpeta de jig

Dentro de una carpeta de `jig start`, las órdenes que leen, abren, comentan, editan, etiquetan o toman trabajo de la cola lo sacan solas: es el proyecto de jighub vinculado al de jig de la carpeta (`{{terminal}} issues`, `{{terminal}} issue ver 12`, `{{terminal}} issue comentar 12 --texto ...`). Si la orden cambia algo, dice qué proyecto usó.

- Las que borran, entran al tronco, aprueban, despliegan o ejecutan lo piden escrito. `{{terminal}} ayuda <orden>` dice si una orden lo admite.
- La carpeta nunca elige el servidor: ese sigue las reglas de [Varios jighub](#varios-jighub).
- Si ningún proyecto que veas está vinculado, o hay varios, no adivina y te lo dice.
- Lo que escribas manda, y después `JH_PROYECTO`. Una ruta que parece un proyecto se escribe `./docs/api`.

### Alias

```sh
{{terminal}} alias poner mios "issues --buscar asignado:yo"
{{terminal}} alias poner ver -- issue ver
{{terminal}} alias lista
{{terminal}} alias quitar mios
```

Lo que escribas detrás del nombre se añade a la orden. Un alias no puede llamarse como una orden ni llevar a otro alias. Se guardan en tu configuración: un proyecto que clonas no puede ponerte ninguno. `{{terminal}} ayuda <alias>` enseña la orden que corre.

## Entrar y salir

```sh
{{terminal}} entrar https://jighub.ejemplo.com
```

Enseña un código de 8 letras. Ábrelo en [la página de dispositivos](/dispositivo), comprueba la IP y el nombre de la máquina, y elige:

- Si vienes a proponer un cambio, el botón «Para proponer cambios» (o «Para proponer desde un derivado») marca lo que hace falta. No aprueba nada: revisas lo marcado y pulsas Aprobar.
- En qué proyectos: los que marques o todos los que puedes ver.
- Qué podrá hacer. Leer va siempre. Si ya tienes un rol en algún proyecto, comentar y proponer salen marcados; si todavía no, no sale nada marcado. Entrar al tronco (unir, revisar, publicar) y aprobar zonas protegidas salen sin marcar, y «todos los que puedes ver» nunca viene elegido.

La sesión aparece en [Máquinas](/ajustes/maquinas), donde se revoca. `{{terminal}} salir` la cierra desde la propia máquina y borra lo guardado.

Nada más entrar, `{{terminal}} primeros-pasos` dice qué le falta a tu cuenta y dónde se hace cada cosa. `{{terminal}} subir` y `jig clone` usan además la sesión de `jig`: si en esa máquina `jig` todavía no entró en el servidor, `{{terminal}} entrar` acaba con la orden `jig login …` que falta.

## Si algo no funciona

```sh
{{terminal}} doctor             # el servidor, el reloj, las sesiones, jig y jigd, dónde puedes crear
{{terminal}} doctor acme/web    # además, si puedes leer y escribir en ese proyecto
{{terminal}} doctor .           # además, el repositorio de git de esta carpeta
```

Comprueba sin cambiar nada: que la dirección conteste y con qué certificado falla, que el reloj no se aparte (con más de 60 s, `jig` falla), tu sesión de `{{terminal}}` y la de `jig`, que `jig` esté, en el `PATH` y al día, que esté `jigd` (sin él, `jig clone` falla), en qué organizaciones puedes crear proyectos y el cupo que queda. Con un proyecto dice si puedes leerlo y escribir en él: en uno privado no basta tu papel en la organización, hace falta uno en el proyecto. Con una carpeta (una con barra se escribe `./a/b`) dice cómo está frente al proyecto, igual que `{{terminal}} subir . --estado`. Sale una línea por comprobación, con la orden que arregla cada problema. Funciona sin haber entrado (`--servidor <dirección>` mira una concreta) y con `--json` lo lee un agente; sale con 0 si no hay fallos.

## Varios jighub

Puedes entrar en más de uno (el de tu empresa y otro): se guarda una sesión por servidor y el acceso de uno nunca se manda a otro.

```sh
{{terminal}} entrar https://jighub.ejemplo.com
{{terminal}} entrar https://otro.ejemplo.com
{{terminal}} quien                                   # los dos
{{terminal}} servidor usar https://jighub.ejemplo.com  # en la carpeta del proyecto
{{terminal}} avisos --servidor https://otro.ejemplo.com
```

Para saber a cuál ir, `{{terminal}}` mira, por este orden: `--servidor`, el apuntado a la carpeta (o a una que la contenga) y, si solo hay una sesión, esa. Con varias y nada que decida, no hace nada y te lo dice. El apunte lo pones tú y queda en tu configuración: un proyecto que clonas no puede elegir servidor. `{{terminal}} servidor soltar` lo quita.

## Agentes

Un agente no entra con código: usa su token `jh_agt_`, pasado por una tubería para que no quede en el historial ni en la lista de procesos.

```sh
{{terminal}} entrar https://jighub.ejemplo.com --con-token < token.txt
```

Para empezar, `{{terminal}} guia` enseña en una pantalla las órdenes del día a día y `{{terminal}} ayuda --json` las da todas como datos. Al llegar a un proyecto, `{{terminal}} proyecto ver` y `{{terminal}} ficha`; las tareas, una a una, en [Agentes y responsables](/ayuda/agentes). Y para quien lleva un proyecto entero, del triaje al cierre: [Llevar un proyecto solo con {{terminal}}](/ayuda/llevar-un-proyecto-con-jh).

Salir borra el token de la máquina, pero no lo revoca: eso se hace en la página del agente. Ver [Tokens](/ayuda/tokens).

Cuando al token le quedan menos de 7 días, cada orden lo dice una vez por la salida de errores, sin tocar lo que imprime (tampoco con `--json`). El de un agente lo renueva su responsable; `token rotar` cambia el secreto, pero no alarga el plazo.

Con esa sesión, un cliente MCP se conecta sin tener el token en su configuración:

```sh
claude mcp add jighub -- {{terminal}} mcp
```

`{{terminal}} mcp` habla MCP por la entrada y la salida estándar y reenvía a `/mcp` del servidor de tu sesión. `--conjuntos codigo,issues` pide solo esos conjuntos de herramientas y `--solo-lectura`, solo las de lectura. Necesita un token personal o de agente: la sesión de quien entró con código no vale en `/mcp`. Para no cerrar la tuya, entra con el token en otra carpeta y dásela al cliente:

```sh
{{terminal_var}}="$HOME/.{{terminal}}-mcp" {{terminal}} entrar https://jighub.ejemplo.com --con-token < token.txt
claude mcp add jighub --env {{terminal_var}}="$HOME/.{{terminal}}-mcp" -- {{terminal}} mcp
```

## Sin nadie delante

En una CI, un despliegue o un agente no hace falta `entrar`. Pon en el entorno, como secretos de la máquina, `JH_TOKEN` (el token `jh_agt_` o `jh_pat_`; o `JH_TOKEN_FILE` con la ruta de un archivo que lo tenga) y `JH_SERVIDOR` (`https://jighub.ejemplo.com`):

```sh
{{terminal}} quien
{{terminal}} proyecto descargar equipo/proyecto "@$CAMBIO" --zip -o codigo.zip
{{terminal}} check publicar equipo/proyecto "@$CAMBIO" pruebas success --url "$ENLACE"
```

No se guarda nada en disco, el token manda sobre las sesiones guardadas, no se imprime, no lo heredan `git` ni `jig` y solo viaja al servidor de `JH_SERVIDOR`: un `--servidor` distinto para la orden, y sin `JH_SERVIDOR` no corre.

## Órdenes

Van aquí por lo que quieres hacer, con unas pocas de cada familia. `{{terminal}} ayuda` las nombra en una línea por grupo, `{{terminal}} ayuda --todo` las lista todas con sus opciones, `{{terminal}} ayuda issue` explica un grupo y `{{terminal}} ayuda <palabra>` enseña las que la mencionan.

### Ponerte al día

```sh
{{terminal}} estado                                         # lo que te toca: revisar, avisos, tus propuestas e issues
{{terminal}} avisos --tipo mencion --proyecto equipo/proyecto
{{terminal}} aviso hecho 1234
{{terminal}} espera-por-mi                                  # lo que espera por ti, primero lo que tiene a alguien parado
{{terminal}} retomar                                        # lo que dejaste a medias
{{terminal}} eventos --desde-ahora
{{terminal}} buscar-issues "is:open asignado:yo"
```

### Encontrar y leer código

```sh
{{terminal}} proyectos
{{terminal}} proyecto ver equipo/proyecto
{{terminal}} abrir equipo/proyecto "@120"                   # la dirección web, para pasársela a una persona
{{terminal}} buscar "func abrir" --proyecto equipo/jig --ruta internal --contexto 2
{{terminal}} buscar-archivos equipo/proyecto "server lenguaje:go"
{{terminal}} archivo ver equipo/proyecto internal/server.go:40-80 go.mod --numeros
{{terminal}} esquema equipo/proyecto internal/server.go     # funciones y tipos, sin leer el archivo entero
{{terminal}} simbolo equipo/proyecto Abrir                  # definición y usos
{{terminal}} llamadas equipo/proyecto Abrir                 # quién la llama (con --a-que, a qué llama)
{{terminal}} leer equipo/proyecto internal/server.go --simbolo Server.Abrir   # solo esa función
{{terminal}} leer 'https://jighub.ejemplo.com/equipo/proyecto/archivo/@120/src/inicio.go#L12-L30'
```

### Saber quién, cuándo y por qué

```sh
{{terminal}} autoria equipo/proyecto internal/server.go --lineas 40-80 --breve
{{terminal}} lineas equipo/proyecto src/inicio.go 12-30     # por qué cambios pasaron
{{terminal}} quien-puso equipo/proyecto "func abrir" --ruta src
{{terminal}} quien-revisa equipo/proyecto internal/server.go
{{terminal}} quien-esta equipo/proyecto src/web             # antes de editar
{{terminal}} comparar equipo/proyecto @120 @140 --diff
{{terminal}} restaurar equipo/proyecto src/inicio.go @110 --ver
```

### Cambiar el código

```sh
{{terminal}} puedo-entrar equipo/proyecto src/inicio.go
{{terminal}} archivo cambiar equipo/proyecto src/inicio.go --buscar "8080" --por "9090"
{{terminal}} propuesta abrir equipo/proyecto --titulo "Arregla el inicio" --carpeta .
{{terminal}} propuesta abrir equipo/proyecto --titulo "Arregla el inicio" --base @120 --parche cambio.diff
{{terminal}} check publicar equipo/proyecto @121 pruebas success
{{terminal}} cambio llevar equipo/proyecto @121 --a v1 --ensayo
{{terminal}} revertir equipo/proyecto @121                  # dice qué pasaría; no escribe sin --confirmar
```

El parche de una propuesta es un diff unificado hecho sobre el cambio que digas en `--base`.

### Revisar y unir

```sh
{{terminal}} propuestas equipo/proyecto --buscar "is:abierta revisor:yo"
{{terminal}} propuesta resumen equipo/proyecto 3            # antes de leer el diff
{{terminal}} propuesta diff equipo/proyecto 3
{{terminal}} propuesta comentar equipo/proyecto 3 --ruta src/inicio.go --linea 12 --texto "Falta el error"
{{terminal}} propuesta revisar equipo/proyecto 3 --version 2 --visto-bueno
{{terminal}} propuesta falta equipo/proyecto 3              # qué le queda para unirse
{{terminal}} propuesta unir equipo/proyecto 3 --version 2
{{terminal}} revisar equipo/proyecto @121 --reparo --texto "Falta una prueba"
{{terminal}} cambio comentar equipo/proyecto @121 --texto "corregido en @124"
{{terminal}} aprobaciones equipo/proyecto
```

### Issues y planificación

```sh
{{terminal}} duplicados equipo/proyecto "Falla al entrar"   # antes de abrir
{{terminal}} issue abrir equipo/proyecto --titulo "Falla al entrar" --texto-de informe.md
{{terminal}} issue etiquetas equipo/proyecto 12 --poner fallo,urgente --quitar duda
{{terminal}} issue depende equipo/proyecto 12 --poner 3,4
{{terminal}} issue mapa equipo/proyecto --hito v1           # qué se puede empezar y qué espera
{{terminal}} issue lote equipo/proyecto 1,2,5 etiquetar --valor fallo
{{terminal}} issue cerrar equipo/proyecto 12 --duplicado-de 7
{{terminal}} triaje equipo/proyecto --incluir sin-responsable,sin-hito   # sin --incluir, sin esas dos
{{terminal}} hoja-de-ruta equipo/proyecto
```

### Conversar y documentar

```sh
{{terminal}} discusiones equipo/proyecto --sin-responder
{{terminal}} discusion responder equipo/proyecto 7 --texto "Con la versión 2"
{{terminal}} buscar-wiki "despliegue"
{{terminal}} pagina ver equipo/proyecto despliegue --a despliegue.md
{{terminal}} pagina editar equipo/proyecto despliegue --version 3 --texto-de despliegue.md
{{terminal}} documentacion buscar "tokens"                  # esta ayuda, sin navegador
```

### Repartir trabajo entre agentes

```sh
{{terminal}} cola tomar equipo/proyecto
{{terminal}} cola soltar equipo/proyecto 12 --motivo "Falta el acceso" --intentado "Probé con el token de pruebas"
{{terminal}} preguntar equipo/proyecto --texto "Que base de datos uso" --opciones postgres,sqlite --parado
{{terminal}} nota dejar equipo/proyecto --ruta src --texto "Las pruebas piden la base levantada"
{{terminal}} enjambre equipo/proyecto                       # tronco, atascos, agentes y cola
{{terminal}} enjambre equipo/proyecto --seguir              # la repite cuando cambia
{{terminal}} enjambre parte --horas 8                       # qué pasó mientras no mirabas
{{terminal}} agente pausar robot --motivo "Revisar lo que hizo"
{{terminal}} gasto presupuesto equipo/proyecto
```

Con el token de una persona, `retomar`, `cola tomar` y `preguntar` necesitan además saber con qué nombre trabajas: `--agente NOMBRE` o la variable `JIG_AGENT`. Con un token de agente sobra.

### Verde, rojo, tareas y despliegues

```sh
{{terminal}} tronco equipo/proyecto
{{terminal}} verificacion por-que equipo/proyecto
{{terminal}} verificacion inestables equipo/proyecto
{{terminal}} incidentes equipo/proyecto
{{terminal}} incidente tomar equipo/proyecto 3               # para que nadie más lo arregle a la vez; soltar: incidente soltar
{{terminal}} tareas equipo/proyecto
{{terminal}} tarea ejecutar equipo/proyecto pruebas
{{terminal}} entornos equipo/proyecto                       # qué @N hay en cada uno
{{terminal}} despliegues equipo/proyecto
```

### Publicar y vigilar lo publicado

```sh
{{terminal}} version notas equipo/proyecto --cambio @120 --desde v1.3
{{terminal}} version siguiente equipo/proyecto --tronco v1
{{terminal}} version publicar equipo/proyecto v1.4 --ensayo
{{terminal}} version bajar equipo/proyecto ultima --en descargas
{{terminal}} proyecto descargar equipo/proyecto @120 --zip -o codigo.zip
{{terminal}} paquetes equipo/proyecto
{{terminal}} sitio ver equipo/proyecto
{{terminal}} dependencias equipo/proyecto
{{terminal}} analisis resultados equipo/proyecto --nivel error
```

### Traer repositorios y administrar

```sh
{{terminal}} subir .                                        # crea el proyecto con el repositorio de git de la carpeta
{{terminal}} bajar proyecto                                # lo baja a una carpeta de jig, o la pone al día
{{terminal}} bajar . --git                                 # trae lo nuevo a tu repositorio de git
{{terminal}} migrar equipo/proyecto github dueno/repositorio
{{terminal}} webhooks equipo/proyecto
{{terminal}} organizacion miembros equipo
{{terminal}} instalacion salud                              # quien administra la instalación
```

## Informes de análisis desde una CI

Con un token que tenga `project.checks` (sin `entrar`: ver «Sin nadie delante», abajo), envía el informe del cambio que probaste:

```sh
{{terminal}} analisis sarif equipo/proyecto "@$CAMBIO" resultados.sarif
```

`analisis informes`, `analisis resultados` y `analisis cubierto` los enseñan (con `--cambio @N`, los de ese cambio; con `cubierto --ruta`, las líneas sin cubrir). Descartar pide `project.settings`. La sesión abierta con código no puede enviar ni descartar: eso va con un token. Ver [Resultados de análisis](/ayuda/analisis).

## Escribir archivos sin carpeta

Sin permiso de entrar cambios no hace falta otro camino: esto queda como propuesta. Para un trabajo largo, `{{terminal}} proyecto derivar` y `{{terminal}} proponer` (abajo). `{{terminal}} contribuir equipo/proyecto` dice cuál te toca.

`{{terminal}} escribir` crea, cambia y borra archivos como un solo cambio. `--base` es el `@N` en el que los leíste: si alguno cambió después, no se escribe nada. `--poner index.md` sube tu `index.md` con esa ruta; `--poner docs/a.md=borrador.md` sube otro archivo. Varios van separados por comas, así que una ruta con `,` o `=` no cabe aquí. Si no puedes entrar directo al tronco, queda como propuesta y lo dice. Con `--id` puedes repetir un envío cortado sin que entre dos veces.

`{{terminal}} escribir acme/web --parche arreglo.diff --ver` dice qué cambiaría un diff unificado sin escribir nada; sin `--ver`, y con `--motivo`, lo aplica como un solo cambio. `--parche -` lo lee de una tubería y `--base` es opcional: sin él, va sobre la punta.

El programa dice qué archivos salen antes de enviarlos. No sube un enlace simbólico, ni sigue una carpeta enlazada que salga de la carpeta en la que estás, ni envía un archivo que lleve el token de tu sesión.

## Proponer desde una carpeta de jig

Si el proyecto exige revisión, `jig land` no entra: se trabaja en la carpeta como siempre (`jig start`, `jig sync`) y se propone desde ella con `--carpeta`. El programa pregunta a jig qué cambió y sobre qué `@N`, lee esos archivos y los sube; antes de enviarlos dice cuáles son. Para subir una versión nueva, `{{terminal}} propuesta version equipo/proyecto 4 --de 1 --carpeta .`, con todos los cambios de la carpeta.

No sube nada si la carpeta es de otro proyecto de jig, trabaja sobre otro tronco, tiene choques sin resolver o lo cambiado pasa de los topes de una propuesta (de fábrica, 200 archivos, 1 MiB por archivo y 8 MiB en total; el servidor dice cuál y cuánto sobra). Un enlace simbólico no se sube. Una carpeta que entra por propuesta no se libera sola: cuando la unan, `jig release`.

Subir una versión y unir piden la versión de la que partes. Si otra persona subió una entretanto, no se hace nada y el programa lo dice.

## Proponer desde un derivado

Es el camino de quien no puede escribir en el original: trabajas en tu [derivado](/ayuda/derivados) con `jig`, entras ahí tus cambios con `jig land` y, desde esa misma carpeta, escribes `{{terminal}} proponer`. El programa deduce el derivado, el tronco y el proyecto original, dice qué rango de `@N` va a proponer y te pide el título y el texto. No sube archivos de tu máquina: la propuesta sale de lo que ya entró en el derivado.

Sin terminal (un agente, un script) todo va por opciones: `--titulo`, `--texto` o `--texto-de`, `--desde` y `--hasta` para acotar, `--derivado` y `--a` si hay más de uno posible, y `--propuesta N --de V` para subir una versión nueva. Si tu derivado no es público, quien lea la propuesta verá esos cambios: el programa pregunta antes de enviar, o exige `--publicar-privado`.

El token necesita leer el derivado y proponer en el original, nada más.

Si todavía no tienes derivado, `{{terminal}} proyecto derivar equipo/proyecto mi-organizacion/nombre` lo crea; ver [Derivados](/ayuda/derivados). Para derivar, al aprobar `{{terminal}} entrar` pulsa «Para proponer desde un derivado»: marca «Todos los que puedes ver», «Crear proyectos nuevos vacíos» y lo de proponer y comentar (entrar al tronco no: los cambios del derivado se entran con `jig`).

Para proponer en un proyecto ajeno, al aprobar `{{terminal}} entrar` pulsa «Para proponer cambios» y marca el proyecto: deja marcados «Abrir propuestas y subir versiones» y, para contestar la revisión, «Comentar y abrir issues».

## Probar una propuesta antes de unirla

`{{terminal}} propuesta descargar equipo/proyecto 3` trae el proyecto entero como queda con la propuesta a una carpeta nueva, sin `git` ni `jig` y sin ejecutar nada de lo traído. Es código que todavía no entró: léelo antes de correrlo.

`propuesta diff` enseña el diff entero de la versión actual. Con `--a ARCHIVO` lo guarda tal cual; abre una carpeta con `jig start`, aplica ahí el archivo con `patch -p1` y prueba como siempre. Los archivos binarios o demasiado grandes no van en el diff: el programa dice cuáles. No entres esa carpeta al tronco: la propuesta se une con `propuesta unir`.

## Esperar

Para ponerte al día antes de empezar, `{{terminal}} tronco novedades equipo/proyecto` dice qué entró en el tronco desde tu última visita (`--visto` la apunta). Para ir viendo lo que pasa, `{{terminal}} eventos --seguir` imprime cada cosa según llega.

Una sola orden aguarda, sin que preguntes en bucle:

- `{{terminal}} esperar propuesta equipo/proyecto 4`: a que una propuesta se pueda unir o entre. Sale con 7 si piden cambios, algo la bloquea (lo que dice `propuesta falta`) o ya no puede avanzar sola (es un borrador, no se pudo poner al día con la de debajo o sus pruebas esperan que una persona apruebe correrlas), y con 6 si la cierran, suben otra versión o llega un comentario o una revisión mientras tanto. Con `--comentario` aguarda justo eso, el comentario o la revisión, y sale con 0. Con `--dependencias` aguarda a que entre aquello de lo que depende, y con `--pruebas`, a que aprueben correr sus pruebas. Las tres opciones van de una en una.
- `{{terminal}} esperar llevada equipo/proyecto 4`: a que la propuesta llegue a los troncos de versión que se pidieron (con `--tronco v1`, solo a ese). Falla si alguno no entra, si nadie lo pidió, si se cierra sin unir o si, sin unir, se atasca (piden cambios, falla o algo la bloquea, o no puede avanzar sola).
- `{{terminal}} esperar version equipo/proyecto v1.4`: a que la versión esté publicada con sus archivos, también la programada. Falla si es un borrador sin hora, si la programada no salió, si la retiran o si sus archivos fallan.
- `{{terminal}} esperar marcador equipo/proyecto produccion`: a que el marcador se mueva de donde está (o del `--desde @N` que digas; con `--tronco`, en el de un tronco de versión). Falla si es fijo o no existe.
- `{{terminal}} esperar cambio equipo/proyecto @12`: las comprobaciones publicadas en un cambio.
- `{{terminal}} esperar revision equipo/proyecto @12`: la revisión de un cambio; falla si queda un reparo abierto.
- `{{terminal}} esperar respuesta equipo/proyecto ID`: la respuesta a una pregunta de un agente.
- `{{terminal}} esperar discusion equipo/proyecto 7`: a que una pregunta tenga respuesta aceptada, o a un comentario nuevo en otra discusión.
- `{{terminal}} esperar evento equipo/proyecto --tipo wiki.edited,conversation.*`: a que pase algo en el proyecto. Sin `--tipo`, cualquier cosa. Dice con qué `--desde` seguir sin perder lo que pase entre una espera y la siguiente.
- `{{terminal}} esperar turno equipo/proyecto`: a que puedas entrar cambios.
- `{{terminal}} vigilar equipo/proyecto src/web/ api.go:10-40 --desde @120`: a que otro cambie lo tuyo (varias rutas, líneas o `--simbolo archivo#Nombre`), diciendo si tocó tus líneas; `--plazo` es cuánto aguarda. Sin esperar: `{{terminal}} cambios … --desde @120`.
- `{{terminal}} esperar ruta equipo/proyecto src/web`: a que un cambio del tronco principal toque ese archivo o esa carpeta. Sin `--desde` empieza en la punta; al terminar dice con qué `--desde` seguir.
- `{{terminal}} esperar verde equipo/proyecto @12`: a que el verificador dé por bueno ese cambio; falla si lo revierten. Sin `@N`, a que el tronco no esté en rojo.
- `{{terminal}} esperar retenido equipo/proyecto A3`: a que aprueben o rechacen un cambio retenido por una zona protegida; falla si lo rechazan.
- `{{terminal}} esperar cola equipo/proyecto`: a que haya una tarea libre en la cola (no la toma). Dice con qué `--desde` seguir: así solo cuentan las que aparezcan después.
- `{{terminal}} esperar issue equipo/proyecto 12`: a que #12 se cierre, por ejemplo porque lo tuyo depende de él. Sale con 7 si se cierra sin hacerse o como duplicado, si se transfiere o si agotó sus intentos en la cola. Con `--comentario` aguarda a que alguien comente.
- `{{terminal}} esperar plan equipo/proyecto 7`: a que una tarea del plan de #7 termine, se descarte o falle, o a que el plan esté entero. También dice con qué `--desde` seguir.
- `{{terminal}} esperar tarea equipo/proyecto ID`: a que una tarea en un runner termine bien.
- `{{terminal}} esperar despliegue equipo/proyecto ID`: a que un despliegue pueda empezar; con `--fin`, a que termine bien.

Con `--json`, lo que contesta cada espera suma `wait`: en qué quedó (`outcome`: `done`, `failed` o `pending`), por qué (`reason`) y una frase (`message`); `wait_for` dice el mismo motivo con `reason=`. En un proyecto archivado, las esperas de revisión, ruta, cola, issue, plan y discusión fallan enseguida (`project_archived`).

Sale con 0 si pasó, 7 si falló, 6 si llega un recado para ti y 9 si se acaba el tiempo: 30 minutos, o lo que diga `--max` (`90s`, `2h`; 24 horas como mucho). Si te retiran el acceso, la espera acaba con un no. `{{terminal}} esperar propuesta equipo/proyecto 4 && {{terminal}} propuesta unir equipo/proyecto 4 --version 2` une solo si todo salió bien. Para dejarlo pedido sin esperar está `propuesta unir --cuando-pase`.

## Conversaciones

`propuesta comentarios` enseña cada hilo con su identificador y si está resuelto. `propuesta hilo resolver equipo/proyecto 4 ID` lo cierra y `propuesta hilo reabrir` lo vuelve a abrir; hace falta poder comentar. Si el proyecto pide resolver las conversaciones antes de unir, con esto se hace sin abrir el navegador. Un agente solo cierra o reabre los hilos que abrió él: en los demás puede contestar «hecho en @N» y los cierra quien los abrió o quien revisa.

## Editar sin pisar

`issue editar` y `propuesta editar` cambian el título (`--titulo`) o el texto (`--texto`, `--texto-de`). Piden `--visto`: la marca que enseña `ver` debajo del texto. Si otra persona cambió el título o el texto después de que los leyeras, no se guarda nada y el programa lo dice.

`etiquetas` y `responsables` ponen (`--poner`) y quitan (`--quitar`) solo lo que nombras; lo demás se queda. Las propuestas no tienen responsables.

## Corregir un comentario tuyo

`issue ver`, `propuesta comentarios` y `cambio comentarios` enseñan el `id` de cada comentario. Con él, `issue comentario editar`, `propuesta comentario editar` y `cambio comentario editar` cambian el texto. Solo valen para comentarios tuyos, y el texto anterior queda en el historial. Para no pisar un cambio hecho mientras tanto (por ti en otra sesión o por otro agente con la misma cuenta), `issue comentario ver`, `propuesta comentario ver`, `cambio comentario ver` o `discusion comentario ver` enseñan el texto y su marca; repítela en `--visto` al editar y, si el texto ya es otro, no se guarda nada. Sin `--visto` se escribe como siempre.

`issue clasificar` pone el hito por su título, el tipo, la fecha límite (`--vence AAAA-MM-DD`) y el estado (`todo`, `doing` o `review`) de un issue a quien puede hacer triaje. `--hito ""`, `--tipo ""` y `--vence ""` los quitan. Lo vencido se ve con `issues equipo/proyecto --buscar is:vencido`.

## Organizaciones

`organizaciones` dice en cuáles estás; `organizacion ver`, `miembros`, `proyectos`, `externos`, `reglas` e `incumplimientos` enseñan cada una, y `organizacion trabajo` lo que hace en ella cada agente y lo que está parado. También se crean y se cambian (`organizacion crear`, `organizacion editar`, `equipo crear`, `equipo sumar`), se invita con `enlace crear` y `org exportar` se lleva lo suyo. Cambiar papeles o reglas pide una persona en la web.

## Ajustes de un proyecto

`proyecto ver` es lo primero al llegar: en una respuesta dice qué es, tu papel, cómo está el tronco, si puedes entrar cambios ahora, qué hay que respetar, los archivos de guía de la raíz y cuánto hay abierto (con `--json`, lo leído de cada parte). `proyecto acceso` y `proyecto reglas` enseñan quién entra y qué se exige. `proyecto editar` cambia el nombre que se enseña, la descripción y las secciones; `congelaciones` y `congelacion crear|quitar` frenan las entradas por un tiempo, y `proyecto marcadores-protegidos` lleva la lista de patrones. Cada cosa pide lo mismo que en la web.

## Cuentas e integraciones

`observados` y `suscripciones` enseñan de qué te llegan avisos. `agentes` lista los tuyos; `agente horario`, `troncos` y `uso` dicen cuándo y dónde puede entrar uno y cuánto usa, `agente informe` qué entró de él y `agente parar` lo detiene en todos sus proyectos. Un agente ve sus topes con `mis-topes`. `aplicaciones`, `aplicaciones-mias` y `envio-git ver` enseñan lo conectado; autorizar una aplicación o configurar el envío es de una persona en la web.

## Seguridad, paquetes y visitas

`claves-filtradas` lista las claves encontradas en el código (nunca su valor) y `clave-filtrada marcar` dice que ya se rotaron. La revisión de claves viene apagada: `clave-filtrada ajustes org/proyecto --buscar si` la enciende (una persona, o un agente con los ajustes del proyecto). `reporte-seguridad crear` avisa de un fallo en privado. `paquetes` y `paquete ver` enseñan lo publicado, y `trafico` las visitas a las páginas. Publicar un aviso de seguridad y retirar una versión de un paquete se hacen en la web.

## Para programas

- Lo que no tiene orden: `{{terminal}} api /projects/org/proyecto/issues` llama a esa ruta de la API (dentro de `/api/v1`) en el servidor en el que entraste e imprime el JSON. Para escribir: `--metodo POST` con `--datos` o `--datos-de cuerpo.json`. No sale a otro servidor ni enseña cabeceras ni el token.
- Listas enteras: `{{terminal}} api "/projects/org/proyecto/issues?limit=100" --paginar` sigue `next_cursor` y saca un solo JSON. Para en 100 páginas (`--max-paginas`, hasta 1000) o en 32 MiB y dice desde qué cursor seguir; ante un 429 espera y sigue.
- Reintentar sin duplicar: `--metodo POST … --clave-idempotencia una-clave-tuya`. Repetido con la misma clave y el mismo cuerpo (10 minutos) devuelve la respuesta de la primera vez.
- `--json` devuelve la respuesta de la API. Los caracteres de control salen escapados.
- `--campos number,title,author.name` recorta ese JSON para que ocupe menos (implica `--json`; vale donde valga `--json`). En una lista `{data, next_cursor}` los campos son los de cada elemento y `next_cursor` se conserva, igual que los demás valores sueltos (`truncated`, `total`). El punto baja un nivel, también dentro de listas: `labels.name`. Un campo que ningún elemento tiene es un error que dice cuáles hay; la orden ya se habrá hecho, así que en una que escribe no la repitas. Los errores salen enteros.
- Nunca pregunta nada: si falta algo, falla y lo dice. La excepción es `proponer` con una terminal delante.
- Una orden mal escrita (faltan o sobran argumentos, opción desconocida o sin valor) dice qué falló, enseña el uso y la ayuda de esa orden y, si hay una errata clara, propone la parecida.
- Códigos de salida: 0 bien, 2 orden mal escrita, 3 sin sesión, 4 sin permiso, 5 no existe, 6 choca con lo que hay, 7 rechazado, 8 servidor o red, 9 se acabó el tiempo de «esperar», 1 otro fallo.
- La sesión se guarda en el llavero del sistema (el Llavero en macOS, `secret-tool` en Linux, el Administrador de credenciales en Windows). Si no lo hay o no responde (en Windows, por ejemplo, al entrar por SSH), queda en un archivo que solo puede leer tu cuenta, y `{{terminal}} entrar` lo avisa. Si el llavero se bloquea o deja de responder después, las órdenes lo dicen, y `{{terminal}} salir` no da por borrado lo que sigue en él.
- `{{terminal_var}}` cambia la carpeta donde se guarda la sesión, para tener otra identidad en la misma máquina. Con ella la sesión va siempre a un archivo de esa carpeta.

## Qué se guarda

Una sesión por servidor, en el llavero o, si no lo hay, en un archivo que solo tu cuenta del sistema puede leer (600, en una carpeta 700) dentro de tu carpeta de configuración. El programa solo manda cada token al servidor con el que entraste, no sigue redirecciones y exige https salvo en tu propia máquina. Nunca imprime el token.

Los textos que escriben otras personas pueden intentar mandar órdenes a tu terminal. El programa quita esos caracteres antes de enseñarlos.

Si tu organización exige aprobar las aplicaciones, una dueña tiene que aprobar el identificador `jighub-terminal`.
