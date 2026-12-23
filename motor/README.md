# motor: `jighubd`

El servidor que guarda los proyectos de jighub. El motor del tronco es la biblioteca de [jig](https://github.com/commonriskpro/jig), abierta solo para alojar: no crea carpetas de trabajo ni ejecuta comandos de ningún proyecto, que se prueban en runners. La red (personas, tokens, cuotas y avisos) está en `jighubd/src/net`. Licencia Apache-2.0, como el resto de jighub.

Ocupa el sitio de `jigd`: mismo hogar, socket, `jigd.toml` y argumentos (salvo `--dash`). `jighubd --version` imprime `jig @N`.

## Compilar y probar

`jighubd` usa partes de la biblioteca que la etiqueta de jig fijada en `Cargo.toml` (`302`) no tiene, así que **contra esa etiqueta no compila**. Hace falta el código de jig 303. Si la 303 todavía no está publicada en el repositorio de jig, esta carpeta queda solo para leer.

Con una copia del código de jig 303 fuera de este repositorio:

```sh
motor/con-jig.sh <carpeta con jig> build -j 3 --release
motor/con-jig.sh <carpeta con jig> test -j 3 -- --test-threads=3
```

`con-jig.sh` apunta las dependencias a esa carpeta solo mientras dura la orden.

## La capa de red

`jighubd/src/net` es una copia adaptada de la red de jig. `red-de-jig.tsv` dice de qué archivo salió cada uno y qué se hizo con él, y `comprobar.sh` avisa si las dos se separan.
