<div class="jh-hero" align="center">

# {{nombre}}

<p>Una frase que diga qué hace la herramienta, con el verbo primero.</p>

<div class="jh-buttons">

[Instalar](#instalar) [Comandos](#comandos)

</div>

</div>

## Instalar

```sh
# Cambia esta línea por la forma real de instalarla
gestor install {{nombre}}
```

Comprueba que quedó instalada:

```sh
{{nombre}} --version
```

## Comandos

| Comando | Qué hace |
| --- | --- |
| `{{nombre}} init` | Prepara la carpeta actual |
| `{{nombre}} run <archivo>` | Cambia esta fila por tu comando principal |
| `{{nombre}} --ayuda` | Lista todos los comandos y sus opciones |

## Ejemplos

<div class="jh-columns">
<div>

### El caso habitual

```sh
{{nombre}} run entrada.txt
```

</div>
<div>

### Dentro de un script

```sh
{{nombre}} run entrada.txt --silencio || exit 1
```

</div>
</div>

> [!WARNING]
> Si algún comando borra o sobrescribe archivos, dilo aquí y explica cómo simularlo antes.

<details>
<summary>Códigos de salida</summary>

| Código | Significado |
| --- | --- |
| `0` | Terminó bien |
| `1` | Falló la operación |
| `2` | Argumentos no válidos |

</details>

## Licencia

Di aquí bajo qué licencia se publica.
