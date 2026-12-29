# motor: `jighubd`

El servidor que guarda los proyectos de jighub. El motor del tronco es la biblioteca de [jig](https://github.com/jighub-dev/jig), abierta solo para alojar: no crea carpetas de trabajo ni ejecuta comandos de ningún proyecto, que se prueban en runners. La red (personas, tokens, cuotas y avisos) está en `jighubd/src/net`. Licencia Apache-2.0, como el resto de jighub.

Ocupa el sitio de `jigd`: mismo hogar, socket, `jigd.toml` y argumentos (salvo `--dash`). `jighubd --version` imprime `jig @N`, y `jighubd --home <hogar> --check [proyecto…]` comprueba lo guardado contra sus huellas, y que no falte nada, sin cambiar nada (0 bien, 1 daño o faltas, 2 sin comprobar).

## Compilar y probar

`Cargo.toml` fija la etiqueta `317` de jig y `Cargo.lock` la confirmación. Desde esta carpeta, con la versión de Rust de `rust-toolchain.toml`:

```sh
JIGHUBD_JIG_N=317 cargo build -j 3 --release --locked
cargo fetch --locked   # las pruebas leen sin red las dependencias de todas las plataformas
cargo test -j 3 --locked -- --test-threads=3
```

`JIGHUBD_JIG_N` es el número que imprime `jighubd --version`.

## La capa de red

`jighubd/src/net` es una copia adaptada de la red de jig. `red-de-jig.tsv` dice de qué archivo salió cada uno y qué se hizo con él, y `comprobar.sh` avisa si las dos se separan.
