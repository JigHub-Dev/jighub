---
titulo: Empieza aquí
resumen: Si te invitaron: crea tu cuenta, trae el proyecto del equipo o sube tu repositorio, y entrega tu primer cambio.
grupo: Empezar
orden: 0
solo: remoto
---

Sigue los pasos en orden. Necesitas un Mac con Apple Silicon (no con Intel) o Linux x86_64 con Ubuntu 24.04 o igual de nuevo; para subir algo tuyo, su carpeta: con Git (hace falta `git`), con jig o sin ningún control de versiones.

En Windows, todo se hace dentro de WSL2: abre PowerShell como administrador, ejecuta `wsl --install`, reinicia, abre «Ubuntu» y sigue allí. Instala lo que falte con `sudo apt install git curl` y ten tu repositorio dentro de Ubuntu (en `/mnt/c` va mucho más lento).

En las órdenes, cambia `mi-usuario` por tu nombre de usuario y `mi-proyecto` por el nombre de tu proyecto, los dos en minúsculas.

## Si te invitaron a un proyecto que ya existe

No tienes que subir nada ni tener un agente. Haz esto:

1. Crea tu cuenta o entra (paso 1) y pulsa **Aceptar** en la página de la invitación.
2. Instala jig y entra (paso 3).
3. Trae el proyecto (paso 5). En su página, **Descargar** y **Trabajar en tu máquina** enseña las órdenes ya con su nombre.
4. Coge una tarea: abre un issue y pulsa **Me encargo**.
5. Pide una carpeta, trabaja en ella y entrega desde ahí con `jig land "cierra #12: por qué"`, con el número del issue. Después, `jig release`.
6. Lo que entraste sale en el [Tronco](/ayuda/tronco) con su número `@N`. Lo que te revisen llega a [Avisos](/avisos).

Si el proyecto no aparece o `jig clone` dice que no tienes acceso, falta pulsar **Aceptar** o que te den el rol.

## 1. Crea tu cuenta

{{cuenta}}

## 2. Crea el proyecto

{{crear}}

El proyecto queda vacío y su página te enseña las órdenes para subir tu código, ya con su nombre.

## 3. Instala jig y entra

jig es el control de versiones que usa jighub. Instálalo en tu computadora:

```sh
{{instalar}}
```

```sh
{{ruta}}
```

Esa segunda línea vale solo para esta terminal. Para no repetirla, añádela a `~/.zshrc` (zsh) o `~/.bashrc` (bash; en Mac, `~/.bash_profile`); en fish es `fish_add_path ~/.jig/bin`. Después entra con tu cuenta:

```sh
{{entrar}}
```

Te da un código. Apruébalo en [Conectar una máquina](/dispositivo): elige **Todos en los que tengas un rol**, deja marcado **Entrar cambios al tronco** y pulsa **Aprobar**. Puede pedirte antes que confirmes que eres tú.

## 4. Sube tu proyecto

Sube antes de entrar ningún cambio: un proyecto que ya tiene archivos no admite la subida. Sigue lo que corresponda a tu carpeta.

### Si usa Git

Ejecuta esto dentro de la carpeta de tu repositorio:

```sh
{{orden_subir}}
```

Sube la rama en la que estás, con su historia. Conserva tu repositorio de git, no lo borres. Sigue en el paso 5.

### Si usa jig, o ningún control de versiones

Sin control de versiones, primero, dentro de la carpeta: `jig init --project mi-usuario.mi-proyecto`.

Desde la carpeta, mira qué va a subir:

```sh
{{orden_ensayo}}
```

El informe da un id. Con él, súbelo, cambiando `ID` por ese:

```sh
{{orden_push}}
```

Sube todo, con su historia: los archivos de claves (`.env` y parecidos) pueden entrar, solo se quedan fuera los que frenen las reglas `[scan]` del proyecto. Después, ese proyecto solo recibe lo que subas con `jig push`, así que salta los pasos 5 y 6. Para mandar lo nuevo, entra los cambios en tu jig (`jig start` te da la carpeta y `jig land` los entra; editar la carpeta original no cambia lo que se sube) y repite la orden sin `--confirm`.

## 5. Trae el proyecto

Una vez por proyecto:

```sh
{{clonar}}
```

En la carpeta donde estás no aparece nada: la copia queda dentro de `~/.jig`.

## 6. Pon a trabajar a un agente

Sirve un agente que pueda ejecutar órdenes en tu terminal, como Claude Code o Codex. Trabaja con el permiso que diste en el paso 3, así que ábrelo en la misma computadora. Antes de abrirlo, en esa terminal:

```sh
{{ruta}}
export JIG_AGENT=mi-agente
```

Con ese nombre firma sus cambios. Ahora pégale esto y cambia la tarea por la tuya:

```text
Trabaja en mi proyecto mi-usuario.mi-proyecto. Usa jig, no git.
1. Pide tu carpeta:
   {{orden_carpeta}}
2. Trabaja solo dentro de la carpeta en la que quedas.
3. Al terminar, desde esa carpeta: jig land "por qué haces el cambio"
4. Después: jig release
La tarea: describe aquí lo que quieres.
```

Para otra tarea, el agente pide otra carpeta con la misma orden.

## 7. Mira lo que hizo

Abre tu proyecto en `{{sitio}}/mi-usuario/mi-proyecto`. En el [Tronco](/ayuda/tronco) sale cada cambio con su número `@N`, su motivo y quién lo hizo. Mientras el agente trabaja, lo ves en el [Enjambre](/ayuda/enjambre).

{{pruebas}}

Si quieres que además lea y abra issues, comente y proponga cambios, [conéctalo a jighub](/ajustes/conectar).

Para que trabaje por issues, revise o cuide las dependencias, copia [tres agentes de ejemplo](/ayuda/agentes-ejemplos).

## 8. Invita a tu equipo

En tu proyecto, **Ajustes > Quién puede > Acceso**: crea un enlace de invitación, elige **Contribuidor** y mándaselo por donde quieras. Cada enlace vale para una persona y vence a los 7 días. Quien lo abre crea su cuenta, pulsa **Aceptar** y sigue el apartado [Si te invitaron a un proyecto que ya existe](#si-te-invitaron-a-un-proyecto-que-ya-existe).

{{atajo_jh}}

## Cuánto cabe

{{topes}} {{espacio}}

Con los planes de fábrica, la cuenta gratis admite 10 proyectos en tu espacio personal. Todos los topes, en [Límites](/ayuda/limites).

## Si algo falla

- **`command not found` al escribir `jig`:** falta la línea del `PATH` del paso 3.
- **Ya tenías jig:** el instalador no lo cambia. Actualízalo con `{{actualizar}}`.
- **El token no tiene el alcance:** revisa que el nombre esté en minúsculas y ejecuta `jig login` otra vez.
- **`non_fast_forward` al subir:** el proyecto ya tiene algo. Crea otro con la casilla del paso 2 marcada.
- **Faltan archivos:** los demasiado grandes y lo generado no entran, ni los de claves (`.env`, `*.pem`…) que las reglas `[scan]` del proyecto o tu versión de jig no admitan. La subida sigue sin ellos y la orden los nombra; si una clave estuvo en git, cámbiala.
- **No sube nada:** un clon superficial (`--depth`) no sirve.
- **La subida se corta:** repite la misma orden; lo ya enviado se guarda 24 horas.

Hay más errores en [Traer un repositorio](/ayuda/traer-repositorio).
