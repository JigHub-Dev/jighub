---
titulo: Acceso solo desde tus redes
resumen: Cómo limitar una organización a las direcciones de la empresa, y qué queda dentro y fuera del límite.
grupo: Cuentas y permisos
orden: 26
---

Una organización puede admitir solo las direcciones que tú digas: las de la oficina, la VPN o las salidas de CI.

## Ponerlo

En la organización, pestaña **Redes**. Escribe una dirección o un rango por línea:

```
203.0.113.7
198.51.100.0/24
2001:db8::/32
```

Lo cambian los dueños desde la web, confirmando que son ellos. La lista tiene que incluir la dirección desde la que
guardas: si no, no se guarda. Para quitar el límite, deja la lista vacía.

## Qué pasa fuera de las redes

Quien es miembro, tiene un rol en un proyecto de la organización o administra la instalación solo ve lo público de ella, y
donde antes entraba lee «Desde esta red no se entra». Quien no tiene ningún vínculo no nota nada: lo público sigue siendo
público y se puede comentar y proponer como antes. Otras organizaciones no cambian.

Vale para la web, la [API](/ayuda/api), los [tokens](/ayuda/tokens), las aplicaciones, el registro de paquetes y las
descargas. Los intentos desde fuera quedan en la auditoría, agrupados.

## jig, runners y CI

La dirección se comprueba **cuando se pide o se renueva el token**, no en cada operación de jig: el servidor de jig no mira
redes. Un token ya emitido vale hasta que vence, unos minutos. Añade a la lista las direcciones de tus runners y de CI; si
usas CI alojado por un tercero, necesitas los rangos que publique.

## Lo que no cubre

- Los correos y avisos push siguen llegando, con sus títulos.
- SCIM: lo llama tu proveedor de identidad.
- Los espejos entrantes siguen recibiendo avisos del otro servidor.
- La exportación de tus propios datos.

## Si te quedas fuera

Si cambian las direcciones de la empresa y ningún dueño puede entrar, la administración de la instalación quita el límite
desde **Administración, Organizaciones**, en la ficha de la organización.

Si esa pantalla tampoco está al alcance (nadie de la administración puede entrar en la web), quien maneja el servidor lo
quita con una orden, dando el nombre corto de la organización, el que sale en su dirección:

```
jighub admin redes-quitar acme
```

Con Docker Compose: `docker compose exec jighub /usr/local/bin/jighub admin redes-quitar acme`. Solo cambia esa
organización, vale desde la siguiente petición sin reiniciar y queda en la auditoría. La orden escribe los rangos que
había, para volver a ponerlos cuando estén corregidos.
