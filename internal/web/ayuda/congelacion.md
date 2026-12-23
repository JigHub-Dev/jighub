---
titulo: Ventanas de congelación
resumen: Fechas en que un tronco no admite cambios, quién puede saltárselas y qué se frena de verdad.
grupo: Conceptos de jig en la web
orden: 19
---

Antes de una entrega, en vacaciones o durante una campaña, puedes cerrar la entrada de cambios entre dos fechas. Leer,
comentar y revisar siguen igual: lo que no se puede es meter cambios. Sobre proponer, mira «Qué frena y qué no».

## Poner una ventana

En el proyecto, **Ajustes, Congelación**. La pone una persona que administra el proyecto. Se dice:

- **Qué se congela**: todo el proyecto o un solo tronco.
- **Desde y hasta**, siempre en UTC. Sin «desde», empieza ahora. Dura como mucho 92 días.
- **El motivo**, que verá quien se encuentre la puerta cerrada.
- **Quién puede saltársela**: hasta 20 personas que ya puedan meter cambios en el proyecto.

Con **Repetir cada semana**, al acabar se pone la siguiente a la misma hora (UTC), por ejemplo cada viernes a las 18:00 hasta
el lunes. Dura como mucho 6 días, y quitarla acaba la serie. Para entrar algo una sola vez, usa un pase.

Caben 20 ventanas sin acabar. Una ventana no se edita: se quita y se pone otra.

Sin la web: `{{terminal}} congelaciones <organización/proyecto>` y `list_freezes` las enseñan; `{{terminal}} congelacion crear|quitar`,
`create_freeze` y `end_freeze` las ponen y las quitan con el token de una persona que administra el proyecto. La cuenta de un
agente puede verlas, no ponerlas, quitarlas ni pedir un pase.

## Toda la organización

Un dueño puede congelar a la vez todos los proyectos: en la organización, **Reglas, Congelación de toda la organización**
(`/orgs/{org}/congelacion`). Se elige cada proyecto entero o solo su tronco principal. En cada proyecto sale como una ventana
más, con sus pases, y no se quita desde él: se quita entera desde la organización. El proyecto que se cree, se desarchive o
llegue mientras dura la recibe en un minuto aproximadamente. Caben 10 sin acabar.

`GET /api/v1/orgs/{org}/freezes`, `list_freezes` con `org` y `{{terminal}} org congelaciones <organización>` las enseñan.
También se ponen y se quitan sin la web: `POST /api/v1/orgs/{org}/freezes` y `DELETE …/freezes/{id}`, `create_freeze` y `end_freeze` con
`org`, y `{{terminal}} org congelacion crear|quitar`. El token tiene que ser de un dueño, sin recortar a proyectos y con
«congelaciones de toda la organización» marcado. La cuenta de un agente no puede.

## Saltársela

Las personas elegidas como excepción abren un **pase** en la página de la ventana, con un motivo. El pase dura una hora y vale
para lo que hagan con su cuenta: la web, la API y `jig`. No vale para sus agentes. El motivo y lo que entre con el pase quedan
en la auditoría.

Una persona que puede meter cambios y no está en la excepción **pide un pase** con su motivo: en esa página, con `freeze_pass_request` o
con `{{terminal}} congelacion pedir-pase <organización/proyecto> <id> --motivo "…"`. Lo aprueba o rechaza en la web otra
persona que administra el proyecto (si la congelación es de toda la organización, un dueño). Pedirlo no deja entrar nada; si lo
aprueban, el pase dura una hora. Quien lo pidió puede retirarlo y le llega un aviso con la respuesta.

## Qué frena y qué no

Depende de si el jig de tu instalación aplica las ventanas. La página **Congelación** dice cuál es tu caso.

### Cuando jig aplica las ventanas

jighub le pasa cada ventana y es jig quien la hace cumplir: se frena la web, la API y `jig`, por red y por el socket local, sea
de todo el proyecto o de un solo tronco. El verificador de jig tampoco revierte en un tronco congelado: abre un incidente que
espera a una persona y sale en **Para mirar**.

En una ventana de todo el proyecto, los troncos cortos de las propuestas siguen abiertos solo si el jig de tu instalación sabe
dejarlos fuera: se pueden subir versiones nuevas, pero no unirlas. Con uno que no sabe, jig los cierra también y hasta que acabe
no se suben versiones (comentar y revisar sí); para seguir proponiendo, congela solo `principal`. La página **Congelación** dice
cuál es tu caso. Tras actualizar jig, las ventanas ya puestas lo toman solas en un minuto aproximadamente.

Mientras un tronco está congelado tampoco se puede cerrar, ni borrar el proyecto.

Si jig no contesta al poner, quitar o abrir un pase, la ventana sale como **Sin aplicar en jig** y se reintenta sola; mientras
tanto la web y la API ya la respetan. Una quitada que jig no haya confirmado puede seguir frenando a `jig`.

Las excepciones van por la identidad con la que jig reconoce a cada cuenta, así que por el socket local, donde no la distingue,
los pases no sirven: para dejar entrar algo hay que quitar la ventana.

### Con un jig anterior

| Por dónde entra | Todo el proyecto | Un solo tronco |
|---|---|---|
| Web y API de jighub: editar, subir, unir, revertir, sugerencias, aprobar | Se frena | Se frena |
| `jig` desde otra máquina, por red | Se frena | Se frena si el jig de la instalación distingue troncos; si no, solo se avisa |
| `jig` por el socket local del servidor | No se frena | No se frena |
| Reversiones que hace solo el verificador de jig | No se frenan | No se frenan |

Con un jig que distingue troncos, el permiso nombra solo los que no están congelados. Con uno anterior el permiso es por
proyecto y la ventana de un solo tronco no puede negarlo sin cerrar también los demás: la página de la ventana dice cuál de
los dos casos es el tuyo, y si necesitas que frene a `jig`, congela todo el proyecto. Un permiso entregado justo antes de empezar
vale hasta 5 minutos. Si tu instalación habla con jig por su socket local, `jig` no se frena en ningún caso, y la página de la
ventana lo dice.

Con un jig anterior los troncos cortos de las propuestas no se congelan: se puede seguir subiendo versiones. Lo que no se puede es
unirlas.

«Unir cuando pase» sigue pedido y une al acabar la ventana.

## Si algo entra de todos modos

Cuando un cambio entra en un tronco congelado, `principal` u otro (por el socket local, con un jig que no aplica la ventana o
con un permiso entregado justo antes), quien mantiene el proyecto lo ve en **Para mirar** como «Reglas saltadas» y queda en la
auditoría. Si había un pase abierto en ese momento, solo queda en la auditoría. No se revierte nada solo.

## Por la API

`GET /api/v1/projects/{org}/{project}/freezes` lista las ventanas (`jig_pending`: jig aún no la tiene; `removing`: quitada y
sin confirmar en jig; `proposals_open`: es de todo el proyecto y deja subir versiones de propuestas); `POST` pone una (`weekly` la repite cada semana) y `DELETE …/freezes/{id}` la quita. El pase
se abre y se aprueba solo en la web. Lo que una ventana frena responde 403 `cannot_land_now`. Ver [la API](/ayuda/api).
