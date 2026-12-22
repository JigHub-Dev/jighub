---
titulo: Ventanas de congelación
resumen: Fechas en que un tronco no admite cambios, quién puede saltárselas y qué se frena de verdad.
grupo: Conceptos de jig en la web
orden: 19
---

Antes de una entrega, en vacaciones o durante una campaña, puedes cerrar la entrada de cambios entre dos fechas. Leer,
comentar, proponer y revisar siguen igual: lo que no se puede es meter cambios.

## Poner una ventana

En el proyecto, **Ajustes, Congelación**. La pone una persona que administra el proyecto. Se dice:

- **Qué se congela**: todo el proyecto o un solo tronco.
- **Desde y hasta**, siempre en UTC. Sin «desde», empieza ahora. Dura como mucho 92 días.
- **El motivo**, que verá quien se encuentre la puerta cerrada.
- **Quién puede saltársela**: hasta 20 personas que ya puedan meter cambios en el proyecto.

Caben 20 ventanas sin acabar. Una ventana no se edita: se quita y se pone otra.

## Saltársela

Las personas elegidas abren un **pase** en esa misma página, con un motivo. El pase dura una hora y vale para lo que hagan con
su cuenta: la web, la API y `jig`. No vale para sus agentes. El motivo y lo que entre con el pase quedan en la auditoría.

## Qué frena y qué no

| Por dónde entra | Todo el proyecto | Un solo tronco |
|---|---|---|
| Web y API de jighub: editar, subir, unir, revertir, sugerencias, aprobar, espejo | Se frena | Se frena |
| `jig` desde otra máquina, por red | Se frena | No se frena: solo se avisa en jighub |
| `jig` por el socket local del servidor | No se frena | No se frena |
| Reversiones que hace solo el verificador de jig | No se frenan | No se frenan |

El permiso que jig usa por red es por proyecto, no por tronco. Por eso la ventana de un solo tronco no puede negarlo sin cerrar
también los demás. Si necesitas que además frene a `jig`, congela todo el proyecto. Un permiso entregado justo antes de empezar
vale hasta 5 minutos. Si tu instalación habla con jig por su socket local, `jig` no se frena en ningún caso, y la página de la
ventana lo dice.

Los troncos cortos de las propuestas no se congelan: se puede seguir subiendo versiones. Lo que no se puede es unirlas.

«Unir cuando pase» sigue pedido y une al acabar la ventana. Un espejo entrante espera y se reintenta solo.

## Por la API

`GET /api/v1/projects/{org}/{project}/freezes` lista las ventanas; `POST` pone una y `DELETE …/freezes/{id}` la quita. El pase
se abre solo en la web. Lo que una ventana frena responde 403 `cannot_land_now`. Ver [la API](/ayuda/api).
