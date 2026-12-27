---
titulo: Organizaciones con mucha gente
resumen: Buscar, filtrar, descargar la lista, y sumar o cambiar a muchos miembros a la vez.
grupo: Cuentas y permisos
orden: 23
---

## Buscar y filtrar

En **Quién puede > Miembros** puedes buscar por nombre o usuario y filtrar por rol y por personas o agentes. El cuadro de filtros aparece cuando hay más de diez miembros.

## Sumar a varios a la vez

Debajo del formulario de sumar, **Añadir a varios a la vez** (o **Invitar**, donde sumar es invitar): pega los nombres de usuario, hasta 100, y elige lector, contribuidor o mantenedor. Son cuentas que ya existen.

Es lo mismo que sumarlas una a una, con sus topes: en la nube cada persona puede mandar 20 invitaciones en 24 horas y una organización tener 50 sin contestar, y manda la cuota del plan. Al acabar se dice quién no entró y por qué. Si lo que se acaba es el cupo, los que faltaban no se intentan.

## Cambiar a muchos a la vez

En **Quién puede > Miembros**, marca las casillas (o **Marcar los N de la lista**, que respeta el filtro) y elige qué hacer **con los marcados**:

- Ponerles un rol: lector, contribuidor o mantenedor.
- Quitarlos de la organización. Hay que marcar «Sí, quitar a los marcados» y confirmar quién eres.
- Sumarlos a un equipo o sacarlos de él.

El rol y la salida los decide un dueño. Los equipos, quien los administra, y solo si ya tiene lo que el equipo da. De una vez van como mucho 200 cuentas.

A cada cuenta se le aplica lo mismo que si la cambiaras sola: a quien gestiona el directorio de tu empresa no se le quita desde aquí, y cada cambio queda en la auditoría. Los dueños y tu propia cuenta no cambian de rol ni salen en bloque, y en bloque no se nombra a nadie dueño. Al acabar se dice a quién no se aplicó y por qué.

Solo se hace en la web: cambiar miembros es cosa de personas.

## Un equipo en muchos proyectos

En la ficha de un equipo, **Cambiar el acceso a varios proyectos**: marca los proyectos y elige lector, contribuidor o mantenedor, o quita el acceso dado al equipo. Solo salen los proyectos cuyo acceso decides tú, y lo que el equipo hereda de un equipo padre se cambia en el padre. En bloque no se da el rol de dueño. Solo en la web, como el acceso de cada proyecto.

## Descargar la lista

**Descargar CSV** baja los miembros que se ven con el filtro puesto: usuario, nombre, tipo, rol, desde cuándo y sus equipos. La puede bajar cualquier miembro, porque es lo que la pantalla ya enseña, y queda en la auditoría. Las cuentas desactivadas no salen.

Fuera de la web:

```
jh organizacion miembros acme --csv > miembros.csv
jh organizacion miembros acme --papel maintainer --csv
```

Por la API es `GET /api/v1/orgs/{org}/members-export`, con `q`, `role` y `kind`. En MCP, `list_members` con `csv`. Todos piden `org.read`.
