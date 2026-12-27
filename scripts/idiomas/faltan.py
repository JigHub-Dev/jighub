#!/usr/bin/env python3
"""Cuenta, por zona, los textos de la web que todavía solo están en español.

  python3 scripts/idiomas/faltan.py              resumen por zona
  python3 scripts/idiomas/faltan.py ZONA         dónde están los de una zona (archivo:línea texto)
  python3 scripts/idiomas/faltan.py --archivos   textos por archivo

Las zonas están en scripts/idiomas/zonas.txt: cada archivo es de una sola. Es un contador, no un juez: mira lo que parece un
texto para una persona, así que puede pasar por alto alguna palabra suelta o contar de más. Un texto convertido deja de
contar porque ya no está escrito en el archivo. Si una línea es a propósito (un nombre, un ejemplo), se marca con
«// idioma: no».
"""
import collections
import os
import re
import sys

RAIZ = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "..")
DONDE = ["internal", "web/src/js", "web/src/islands"]
# Lo que habla con programas, con la terminal o con quien opera el servidor, no con quien mira la web.
FUERA = re.compile(
    r"^internal/(textos|idioma|store|api|mcpsrv|terminal|scim|registry|dbtest|e2e)/|^internal/web/static/|_templ\.go$|_test\.go$|\.test\.m?js$|/gallery\.templ$|^web/src/js/idioma\.js$"
)

LETRAS = r"A-Za-zÁÉÍÓÚÜÑáéíóúüñ"
ACENTO = re.compile(r"[ÁÉÍÓÚÑáéíóúñ¿¡«»]")
PALABRAS = re.compile(
    r"(?i)(?<![\w/.-])(el|la|los|las|un|una|unos|de|del|al|que|no|se|con|sin|por|para|su|sus|tu|tus|es|son|hay|ya|más|este|esta|ese|esa|lo|le|o|y|en|cuando|quien|como|está|puede|otro|otra|cada|todo|aún|aquí)(?![\w/.-])"
)
SUELTAS = set(
    "Abrir Aceptar Activar Actividad Actualizar Agente Agentes Ajustes Aplicar Aprobar Archivo Archivos Asunto Autor Ayuda "
    "Avisos Borrar Borrador Buscar Cambiar Cambios Cancelar Cerrado Cerrar Ciudad Comentar Comentarios Confirmar Continuar Copiar "
    "Crear Cuenta Cuentas Correo Desactivar Descargar Descripción Editar Eliminar Enviar Entrar Estado Etiquetas Fecha Filtrar "
    "Guardar Hecho Historial Importar Inicio Invitar Miembros Motivo Nombre Ninguno Nueva Nuevo Opcional Organización Orden "
    "Persona Privado Proyecto Proyectos Público Quitar Rechazar Restaurar Revocar Salir Seguir Seguridad Siguiente Anterior "
    "Tarea Tareas Título Todo Todos Tronco Versiones Volver Abierto Abiertos Cerrados Equipo Equipos Rol Dueño Zona".split()
)
CADENA = re.compile(r'"((?:\\.|[^"\\\n])*)"|`([^`]*)`')
CADENA_JS = re.compile(r"""'((?:\\.|[^'\\\n])*)'|"((?:\\.|[^"\\\n])*)"|`((?:\\.|[^`\\])*)`""")
ATRIBUTO = re.compile(r'\b(title|aria-label|placeholder|alt|data-confirm|data-confirmar|data-vacio|label)="([^"]*)"')
NO_ES_TEXTO = re.compile(r"\b(slog|log)\.\w+\(|\bpanic\(|^\s*import\b|SELECT |INSERT |UPDATE |DELETE FROM| WHERE |regexp\.")
CONTROL = re.compile(r"^(if|else|for|switch|case|default|templ|css|script|package|import|func|type|const|var|return|break|continue)\b|^[@{}()\]\[]|^</?|^\.\.\.")


def parece_texto(s):
    """Si una cadena de código parece algo que lee una persona en español."""
    s = s.strip()
    if len(s) < 2 or not re.search("[" + LETRAS + "]{2}", s):
        return False
    if re.match(r"^[a-z0-9_./:#?=&%@-]+$", s) or s.startswith(("/", "http://", "https://", "jighub/", "github.com/")):
        return False
    if ACENTO.search(s):
        return True
    if " " in s:
        return bool(PALABRAS.search(s))
    return s.strip("…:.!?") in SUELTAS


def sin_comentario(linea):
    """Quita el comentario de final de línea sin confundirlo con el // de una cadena."""
    fuera, comilla, i = [], "", 0
    while i < len(linea):
        c = linea[i]
        if comilla:
            if c == "\\" and comilla != "`":
                fuera.append(linea[i : i + 2])
                i += 2
                continue
            if c == comilla:
                comilla = ""
        elif c in "\"`'":
            comilla = c
        elif c == "/" and linea[i : i + 2] == "//":
            break
        fuera.append(c)
        i += 1
    return "".join(fuera)


def cadenas(linea, patron):
    for m in patron.finditer(linea):
        yield next((g for g in m.groups() if g is not None), "")


def textos_go(lineas):
    for n, linea in lineas:
        if NO_ES_TEXTO.search(linea):
            continue
        for s in cadenas(linea, CADENA):
            if parece_texto(s):
                yield n, s


def textos_templ(lineas):
    dentro, guion = False, False
    for n, linea in lineas:
        t = linea.strip()
        if re.match(r"^(templ|css|script) ", t):
            dentro = True
        elif linea.startswith("}"):
            dentro = False
        if not dentro or re.match(r"^templ ", t):
            yield from textos_go([(n, linea)])
            continue
        if "<script" in t or "<style" in t:
            guion = "</script>" not in t and "</style>" not in t
            continue
        if guion:
            guion = "</script>" not in t and "</style>" not in t
            continue
        for m in ATRIBUTO.finditer(t):
            if re.search("[" + LETRAS + "]{2}", m.group(2)) and not re.match(r"^[a-z0-9_./:#-]+$", m.group(2)):
                yield n, m.group(2)
        resto = ATRIBUTO.sub("", t)
        # Las expresiones { … } son código: se miran sus cadenas y se quitan.
        while True:
            m = re.search(r"\{[^{}]*\}", resto)
            if not m:
                break
            for s in cadenas(m.group(0), CADENA):
                if parece_texto(s):
                    yield n, s
            resto = resto[: m.start()] + " " + resto[m.end() :]
        codigo = CONTROL.match(t) and not t.startswith("<")
        if codigo:
            for s in cadenas(resto, CADENA):
                if parece_texto(s):
                    yield n, s
            continue
        # Lo que queda fuera de las etiquetas es el texto de la página.
        visible = re.sub(r"<kbd>[^<]*</kbd>|<code>[^<]*</code>", " ", resto)
        visible = re.sub(r"<(?:[^<>\"]|\"[^\"]*\")*>?", " ", visible)
        if '="' in visible or re.match(r"^[\w-]+\??=", t):
            continue  # un atributo en su propia línea
        # Una llamada a otro componente no es texto; los nombres de atributo que quedan sin valor, tampoco.
        for s in cadenas(visible, CADENA):
            if parece_texto(s):
                yield n, s
        visible = re.sub(r"@[\w.]+(\((?:[^()]|\([^()]*\))*\))?|\b[\w-]+\??=", " ", visible)
        visible = CADENA.sub(" ", visible)
        visible = re.sub(r"&\w+;", " ", visible).strip(" .,:;·()|/«»\"'+-—")
        if re.search("[" + LETRAS + "]{2}", visible) and visible not in ("jighub", "jig", "jh", "Markdown", "README") and not re.match(r"^[a-z0-9_.-]+$", visible):
            yield n, visible


def textos_js(lineas):
    for n, linea in lineas:
        resto = re.sub(r"\btxn?\((?:[^()]|\([^()]*\))*\)", "", linea)
        if re.match(r"^\s*import\b", resto) or "console." in resto:
            continue
        halladas = [s for s in cadenas(resto, CADENA_JS) if parece_texto(s)]
        for s in halladas:
            yield n, s
        jsx = re.sub(r"\{[^{}]*\}", " ", CADENA_JS.sub(" ", resto))
        for m in re.finditer(r">([^<>{}=;]+)<", jsx):
            if parece_texto(m.group(1)):
                yield n, m.group(1).strip()


def textos(ruta):
    lineas, bloque = [], False
    with open(os.path.join(RAIZ, ruta), encoding="utf-8") as f:
        for n, linea in enumerate(f, 1):
            if bloque:
                bloque = "*/" not in linea
                continue
            if linea.lstrip().startswith("/*"):
                bloque = "*/" not in linea
                continue
            if "idioma: no" in linea:
                continue
            linea = sin_comentario(linea.rstrip("\n"))
            if linea.strip():
                lineas.append((n, linea))
    if ruta.endswith(".templ"):
        return list(textos_templ(lineas))
    if ruta.endswith(".go"):
        return list(textos_go(lineas))
    return list(textos_js(lineas))


def archivos():
    for base in DONDE:
        for carpeta, _, nombres in os.walk(os.path.join(RAIZ, base)):
            for nombre in nombres:
                ruta = os.path.relpath(os.path.join(carpeta, nombre), RAIZ)
                if ruta.endswith((".go", ".templ", ".js", ".jsx")) and not FUERA.search(ruta):
                    yield ruta


def zonas():
    de = {}
    with open(os.path.join(RAIZ, "scripts/idiomas/zonas.txt"), encoding="utf-8") as f:
        zona = None
        for linea in f:
            linea = linea.strip()
            if not linea or linea.startswith("#"):
                continue
            if linea.startswith("["):
                zona = linea.strip("[]")
                continue
            if linea in de:
                sys.exit(f"faltan: {linea} está en dos zonas ({de[linea]} y {zona})")
            de[linea] = zona
    return de


def main():
    arg = sys.argv[1] if len(sys.argv) > 1 else ""
    hallados = {r: textos(r) for r in sorted(archivos())}
    hallados = {r: t for r, t in hallados.items() if t}
    if arg == "--archivos":
        for r, t in hallados.items():
            print(len(t), r)
        return
    de = zonas()
    if arg:
        for r, t in hallados.items():
            if de.get(r, "sin zona") == arg:
                for n, s in t:
                    print(f"{r}:{n}  {s[:90]}")
        return
    total, archivos_por = collections.Counter(), collections.Counter()
    for r, t in hallados.items():
        total[de.get(r, "sin zona")] += len(t)
        archivos_por[de.get(r, "sin zona")] += 1
    for z, n in sorted(total.items(), key=lambda x: -x[1]):
        print(f"{n:6d} textos  {archivos_por[z]:4d} archivos  {z}")
    print(f"{sum(total.values()):6d} textos  {sum(archivos_por.values()):4d} archivos  TOTAL")


if __name__ == "__main__":
    main()
