#!/usr/bin/env python3
"""El motor de la batería (scripts/jig/bateria.sh, que es la orden).

Genera una vez, compila los binarios de prueba una vez y reparte las pruebas en partes que corren a la vez, cada una con
su base, según lo que tardó cada prueba la vez anterior. Las de un paquete empiezan en cuanto está su binario. Corre desligado de quien lo pidió: todo va a la carpeta de la
corrida y `adjunta` enseña el progreso.

  bateria.py llave [--exclude P]… [-- argumentos]     huella de la carpeta y los argumentos
  bateria.py lanzar RAIZ --llave K [--otra-vez] [./paquete…]
  bateria.py adjunta RAIZ [LLAVE] [--solo-viva]       sale con 100 si no hay a qué adjuntarse
  bateria.py busca RAIZ [LLAVE]                       lo mismo, sin enseñar nada
  bateria.py parar RAIZ
  bateria.py motor CORRIDA [./paquete…]               solo lo llama bateria.sh --motor
  bateria.py guarda DESTINO BINARIO …                 solo como `go test -exec`
"""
import collections
import fcntl
import fnmatch
import hashlib
import heapq
import json
import math
import os
import re
import shutil
import signal
import subprocess
import sys
import threading
import time

TROZO_S = 20  # lo que se procura que dure cada parte
SIN_MEDIDA_S = 1.0  # lo que se supone de una prueba de un paquete sin ninguna medida
PLAZO_PARTE = os.environ.get("JIGHUB_PLAZO") or "15m"  # «30m» en una máquina cargada
LINEAS_POR_FALLO = 150
NOMBRE = re.compile(r"^(Test|Fuzz|Example)")
INFORME = re.compile(r"--- (PASS|FAIL|SKIP): (\S+) \(([\d.]+)s\)")
CAMBIO = re.compile(r"=== (?:RUN|CONT|NAME|PAUSE)\s+(\S+)")
RUIDO = re.compile(r"^\d{4}/\d\d/\d\d \d\d:\d\d:\d\d (INFO|DEBUG) |^time=\S+ level=(INFO|DEBUG) ")


def decir(*texto):
    print(*texto, flush=True)


def leer(ruta, por_omision=None):
    try:
        with open(ruta, errors="replace") as f:
            return f.read()
    except OSError:
        return por_omision


def escribir(ruta, texto):
    tmp = "%s.%d" % (ruta, os.getpid())
    with open(tmp, "w") as f:
        f.write(texto)
    os.replace(tmp, ruta)


# ---- Corridas: lanzar, adjuntar y parar ----


def corridas(raiz):
    base = os.path.join(raiz, "corridas")
    try:
        nombres = sorted(os.listdir(base), reverse=True)
    except OSError:
        return []
    return [os.path.join(base, n) for n in nombres]


def viva(corrida):
    if os.path.exists(os.path.join(corrida, "codigo")):
        return False
    pid = leer(os.path.join(corrida, "pid"))
    if not pid:
        return False
    try:
        os.kill(int(pid), 0)
    except (OSError, ValueError):
        return False
    return True


def llave_de(corrida):
    return leer(os.path.join(corrida, "llave"), "").strip()


def buscar(raiz, llave, solo_viva):
    """La corrida a la que adjuntarse: con llave, una viva con ella o una terminada cuyo resultado nadie llegó a ver."""
    if not llave:
        todas = corridas(raiz)
        return next((c for c in todas if viva(c)), todas[0] if todas else None)
    for c in corridas(raiz):
        if llave_de(c) != llave:
            continue
        if viva(c):
            return c
        codigo = leer(os.path.join(c, "codigo"))
        if solo_viva or codigo not in ("0", "1") or os.path.exists(os.path.join(c, "visto")):
            return None
        return c if time.time() - os.path.getmtime(os.path.join(c, "codigo")) < 1800 else None
    return None


def seguir(corrida):
    """Copia a la salida el registro de la corrida hasta que termina, y sale como ella."""
    leido, muerta = 0, 0
    ruta = os.path.join(corrida, "salida.log")
    while True:
        codigo = leer(os.path.join(corrida, "codigo"))
        try:
            with open(ruta, "rb") as f:
                f.seek(leido)
                trozo = f.read()
        except OSError:
            trozo = b""
        leido += len(trozo)
        try:
            sys.stdout.buffer.write(trozo)
            sys.stdout.flush()
        except OSError:
            return 129  # quien miraba se fue; la corrida sigue
        if codigo is not None:
            escribir(os.path.join(corrida, "visto"), "")
            return int(codigo)
        muerta = 0 if viva(corrida) else muerta + 1
        if muerta > 3:
            decir("el motor de la batería murió sin dar resultado (registros en %s)" % corrida)
            return 3
        time.sleep(1)


def lanzar(raiz, argumentos):
    llave, otra, paquetes = "", False, []
    while argumentos:
        a = argumentos.pop(0)
        if a == "--llave":
            llave = argumentos.pop(0)
        elif a == "--otra-vez":
            otra = True
        elif a.startswith("-"):
            decir("no entiendo «%s»: no arranco ninguna batería" % a)
            return 2
        else:
            paquetes.append(a)
    os.makedirs(os.path.join(raiz, "corridas"), exist_ok=True)
    ya = buscar(raiz, llave, solo_viva=otra) if llave else None
    if ya:
        decir("esta batería ya estaba lanzada: %s" % os.path.basename(ya))
        return seguir(ya)
    # Los registros de las últimas; lo pesado de cada una ya se borró al terminar.
    for vieja in corridas(raiz)[9:]:
        if not viva(vieja):
            shutil.rmtree(vieja, ignore_errors=True)
    ident = "%s-%s-%d" % (time.strftime("%Y%m%d-%H%M%S"), llave[:8] or "sin", os.getpid())
    corrida = os.path.join(raiz, "corridas", ident)
    os.makedirs(corrida)
    escribir(os.path.join(corrida, "llave"), llave)
    # Copia fija, para adjuntarse o parar aunque la carpeta de la que salió ya no esté.
    shutil.copyfile(os.path.abspath(__file__), os.path.join(raiz, "motor.py"))
    with open(os.path.join(corrida, "salida.log"), "wb") as registro:
        hijo = subprocess.Popen(
            ["bash", "scripts/jig/bateria.sh", "--motor", corrida] + paquetes,
            stdin=subprocess.DEVNULL,
            stdout=registro,
            stderr=subprocess.STDOUT,
            start_new_session=True,  # no muere con la conexión
            env=dict(os.environ, JIGHUB_BATERIA=ident),
        )
    escribir(os.path.join(corrida, "pid"), str(hijo.pid))
    decir("batería %s en %s (sigue sola; `bateria.sh --ver` la vuelve a mostrar)" % (ident, os.uname()[1]))
    return seguir(corrida)


def marcados(idents):
    """Los procesos que llevan en su entorno la marca de alguna de esas corridas: el motor y todo lo que lanzó."""
    marcas = ["JIGHUB_BATERIA=%s" % i for i in idents]
    pids = set()
    if os.path.isdir("/proc"):
        for pid in os.listdir("/proc"):
            if not pid.isdigit():
                continue
            try:
                with open("/proc/%s/environ" % pid, "rb") as f:
                    entorno = f.read().split(b"\0")
            except OSError:
                continue
            if any(m.encode() in entorno for m in marcas):
                pids.add(int(pid))
    else:  # macOS: «ps -E» enseña el entorno de los procesos propios
        r = subprocess.run(["ps", "-A", "-E", "-ww", "-o", "pid=,command="], stdout=subprocess.PIPE, check=False)
        for linea in r.stdout.decode(errors="replace").splitlines():
            campos = linea.split()
            if any(m in campos for m in marcas):
                pids.add(int(campos[0]))
    pids.discard(os.getpid())
    return pids


def parar(raiz):
    """Para todas las corridas vivas, también la que espera turno, y no vuelve hasta comprobar que no queda nada suyo."""
    todas = corridas(raiz)
    vivas = [c for c in todas if viva(c)]  # la más nueva primero: la que espera no llega a empezar
    idents = [os.path.basename(c) for c in todas]

    def quedan():
        motores = {int(leer(os.path.join(c, "pid"))) for c in todas if viva(c)}
        return motores | marcados(idents)

    if not vivas and not quedan():
        return 100
    for c in vivas:
        decir("paro %s" % os.path.basename(c))
        try:
            os.kill(int(leer(os.path.join(c, "pid"))), signal.SIGTERM)
        except OSError:
            pass
    for _ in range(120 if vivas else 0):
        if not quedan():
            decir("parada y limpia: no queda ningún proceso de la batería")
            return 0
        time.sleep(0.5)
    for _ in range(10):
        resto = quedan()
        if not resto:
            decir("parada a la fuerza: no queda ningún proceso; puede quedar su PostgreSQL de prueba y sus temporales")
            return 0
        for pid in resto:
            matar(pid)
        time.sleep(0.5)
    decir("NO se pudo parar: siguen los procesos %s" % " ".join(str(p) for p in sorted(quedan())))
    return 1


# ---- Motor ----


class Interrumpida(BaseException):
    pass


class Fallo(Exception):
    """No se puede seguir: el código con que sale la batería."""

    def __init__(self, codigo, texto):
        Exception.__init__(self, texto)
        self.codigo = codigo


class Parte:
    def __init__(self, paquete, pruebas, estimado):
        self.paquete, self.pruebas, self.estimado = paquete, pruebas, estimado


class Motor:
    def __init__(self, corrida, paquetes):
        self.corrida = corrida
        self.raiz = os.path.dirname(os.path.dirname(corrida))
        self.arbol = os.getcwd()
        self.elegidos = paquetes
        linux = sys.platform.startswith("linux")
        nucleos = os.cpu_count() or 4
        if linux:
            omision, self.hilos, self.compila = nucleos + nucleos // 4, 4, nucleos
        else:  # una máquina que se usa para más cosas: poco a la vez
            omision, self.hilos, self.compila = 3, 3, 3
        self.obreros = int(os.environ.get("JIGHUB_PARTES") or omision)
        # Con la máquina compartida se pide menos: «go list», «compile» y «vet» a la vez.
        self.compila = int(os.environ.get("JIGHUB_PAQUETES") or self.compila)
        self.bin = os.path.join(corrida, "bin")
        self.partes = os.path.join(corrida, "partes")
        # Corto: hay pruebas que abren sockets dentro. JIGHUB_TMP, para una máquina cuyo /tmp vive en memoria (`/var/tmp`).
        self.tmp = os.path.join(os.environ.get("JIGHUB_TMP") or "/tmp", "jb%d" % os.getpid())
        self.puerto = os.environ["JIGHUB_PG_PUERTO"]
        self.cerrojo = threading.Condition()
        self.cola, self.en_curso, self.numero, self.hechas, self.total_partes = [], 0, 0, 0, 0
        self.compilando, self.parada, self.medidos = False, False, None
        self.hijos = set()
        self.resultados = {}  # (paquete, prueba) -> (PASS|FAIL|SKIP, segundos)
        self.existen = []
        self.saltadas = []  # (paquete, prueba o subprueba, motivo)
        self.salidas = {}  # (paquete, prueba) -> líneas de una que falló
        self.otros = []  # fallos que no son de una prueba: (qué, salida)
        self.inicio = time.time()

    # -- procesos --

    def popen(self, orden, **mas):
        with self.cerrojo:
            if self.parada:
                raise Fallo(130, "interrumpida")
            p = subprocess.Popen(orden, stdin=subprocess.DEVNULL, start_new_session=True, **mas)
            self.hijos.add(p)
        return p

    def esperar(self, p):
        p.wait()
        with self.cerrojo:
            self.hijos.discard(p)
        return p.returncode

    def correr(self, orden, cwd=None, env=None):
        """(estado, salida) de una orden."""
        p = self.popen(orden, cwd=cwd, env=env, stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
        salida = p.stdout.read().decode(errors="replace")
        return self.esperar(p), salida

    def paso(self, que, orden, codigo=1, cwd=None, env=None):
        estado, salida = self.correr(orden, cwd=cwd, env=env)
        if estado:
            decir(salida[-20000:])
            raise Fallo(codigo, que)
        return salida

    def sql(self, orden):
        self.paso("PostgreSQL", ["psql", "-h", "127.0.0.1", "-p", self.puerto, "-U", "postgres", "-d", "postgres",
                                 "-v", "ON_ERROR_STOP=1", "-qAt", "-c", orden], codigo=3)

    # -- preparar --

    def paquetes(self):
        """Lo que hay que probar: {directorio relativo: ruta de importación}, y si entra el SDK de Go."""
        sdk = not self.elegidos
        pedidos = []
        for p in self.elegidos:
            if p == "./sdk/go":
                sdk = True
            elif os.path.isdir(p) and any(f.endswith(".go") for f in os.listdir(p)):
                pedidos.append(p)
            else:  # la búsqueda de culpable repite la selección en árboles anteriores, donde puede no existir aún
                decir("no está en este árbol: %s" % p)
        if self.elegidos:
            decir("pruebas de lo tocado: %s" % " ".join(self.elegidos))
        else:
            pedidos = ["./..."]
        con_pruebas = {}
        if pedidos:
            formato = "{{if or .TestGoFiles .XTestGoFiles}}{{.ImportPath}}\t{{.Dir}}{{end}}"
            estado, salida = self.correr(["go", "list", "-f", formato] + pedidos)
            if estado:
                decir(salida)
                raise Fallo(1, "go list")
            for linea in salida.splitlines():
                if "\t" in linea:
                    ruta, carpeta = linea.split("\t", 1)
                    con_pruebas[os.path.relpath(os.path.realpath(carpeta), os.path.realpath(self.arbol))] = ruta
        return con_pruebas, sdk

    def orden_compilar(self, que):
        """`go test` que, en vez de probar, deja cada binario en self.bin (subcomando guarda)."""
        gotmp = os.path.join(self.corrida, "gotmp")
        os.makedirs(gotmp, exist_ok=True)
        os.makedirs(self.bin, exist_ok=True)
        guarda = "%s %s guarda %s" % (sys.executable, os.path.abspath(__file__), self.bin)
        orden = ["go", "test", "-p", str(self.compila), "-vet=off", "-count=1", "-exec", guarda] + que
        return orden, dict(os.environ, GOTMPDIR=gotmp, JIGHUB_ARBOL=self.arbol)

    def compilar_y_repartir(self, que, pkgs):
        """Compila todo y va repartiendo las pruebas de cada paquete según aparece su binario."""
        registro = os.path.join(self.corrida, "compilar.log")
        orden, env = self.orden_compilar(que)
        with open(registro, "wb") as f:
            p = self.popen(orden, env=env, stdout=f, stderr=subprocess.STDOUT)
        faltan = set(pkgs)
        while True:
            terminado = p.poll() is not None
            listos = sorted(d for d in faltan if os.path.exists(self.binario(d)))
            if listos:
                faltan.difference_update(listos)
                listas = self.listar(listos)
                self.existen += [(d, t) for d, pruebas in listas.items() for t in pruebas]
                self.repartir(listas)
            if terminado:
                break
            time.sleep(0.5)
        if self.esperar(p):
            decir("\n".join(l for l in leer(registro, "").splitlines() if not l.startswith("ok ")))
            raise Fallo(1, "compilar")
        if faltan:
            raise Fallo(1, "sin binario de prueba: %s" % " ".join(sorted(faltan)))

    def binario(self, paquete):
        return os.path.join(self.bin, paquete.replace("/", "__"))

    def listar(self, pkgs):
        """{paquete: [pruebas]} según cada binario: lo que existe de verdad."""
        def uno(d):
            estado, salida = self.correr([self.binario(d), "-test.list", "."], cwd=d, env=self.entorno("postgres"))
            if estado:
                raise Fallo(1, "no se listan las pruebas de %s:\n%s" % (d, salida))
            return d, [l for l in salida.split() if NOMBRE.match(l)]

        return dict(en_paralelo(uno, sorted(pkgs), self.compila))

    def entorno(self, base):
        env = dict(os.environ, GOMAXPROCS=str(self.hilos), TMPDIR=self.tmp)
        env["JIGHUB_TEST_DATABASE_URL"] = "postgres://jighub@127.0.0.1:%s/%s?sslmode=disable" % (self.puerto, base)
        return env

    # -- repartir y correr --

    def tiempos(self):
        try:
            return json.loads(leer(os.path.join(self.raiz, "tiempos.json"), "{}"))
        except ValueError:
            return {}

    def repartir(self, listas):
        if self.medidos is None:
            self.medidos = self.tiempos()
        medidos = self.medidos
        for d, pruebas in listas.items():
            if not pruebas:
                continue
            sabidos = [medidos["%s %s" % (d, t)] for t in pruebas if "%s %s" % (d, t) in medidos]
            omision = sum(sabidos) / len(sabidos) if sabidos else SIN_MEDIDA_S
            pesos = sorted(((medidos.get("%s %s" % (d, t), omision), t) for t in pruebas), reverse=True)
            n = min(len(pesos), max(1, int(math.ceil(sum(p for p, _ in pesos) / TROZO_S))))
            cajas = [(0.0, i, []) for i in range(n)]
            for peso, t in pesos:  # la más larga que quede, a la parte que menos lleva
                total, i, dentro = heapq.heappop(cajas)
                dentro.append(t)
                heapq.heappush(cajas, (total + peso, i, dentro))
            for total, _, dentro in cajas:
                self.encolar(Parte(d, dentro, total))

    def encolar(self, parte):
        with self.cerrojo:
            self.total_partes += 1
            heapq.heappush(self.cola, (-parte.estimado, self.total_partes, parte))
            self.cerrojo.notify_all()

    def obrero(self):
        while True:
            with self.cerrojo:
                while not self.cola and (self.en_curso or self.compilando) and not self.parada:
                    self.cerrojo.wait()
                if not self.cola or self.parada:
                    self.cerrojo.notify_all()
                    return
                _, _, parte = heapq.heappop(self.cola)
                self.en_curso += 1
                self.numero += 1
                n = self.numero
            try:
                self.probar(parte, n)
            except Exception as e:  # que un fallo del motor no pase por verde ni cuelgue a los demás
                with self.cerrojo:
                    self.otros.append(("parte %d de %s" % (n, parte.paquete), repr(e)))
            finally:
                with self.cerrojo:
                    self.en_curso -= 1
                    self.cerrojo.notify_all()

    def probar(self, parte, n):
        base = "bat_%d" % n
        self.sql("CREATE DATABASE %s OWNER jighub" % base)
        ruta = os.path.join(self.partes, "%03d-%s.log" % (n, parte.paquete.replace("/", "_")))
        patron = "^(%s)$" % "|".join(parte.pruebas)
        orden = [self.binario(parte.paquete), "-test.v=test2json", "-test.count=1", "-test.paniconexit0",
                 "-test.timeout=" + PLAZO_PARTE, "-test.run", patron]
        t = time.time()
        with open(ruta, "wb") as registro:
            estado = self.esperar(self.popen(orden, cwd=parte.paquete, env=self.entorno(base), stdout=registro,
                                             stderr=subprocess.STDOUT))
        empezadas, informes, salidas, saltadas, cola = leer_registro(ruta)
        malas = []
        with self.cerrojo:
            for prueba in parte.pruebas:
                if prueba in informes:
                    self.resultados[parte.paquete, prueba] = informes[prueba]
                    if informes[prueba][0] == "FAIL":
                        malas.append(prueba)
                        self.salidas[parte.paquete, prueba] = salidas.get(prueba, [])
            self.saltadas += [(parte.paquete, s, m) for s, m in saltadas]
            faltan = [p for p in parte.pruebas if p not in informes]
            rotas = [p for p in faltan if p in empezadas]
            # El proceso murió (pánico, plazo): la que corría falla y las que no llegaron a empezar van a otra parte.
            for prueba in rotas:
                self.resultados[parte.paquete, prueba] = ("FAIL", time.time() - t)
                self.salidas[parte.paquete, prueba] = salidas.get(prueba, []) + ["el proceso de pruebas murió:"] + cola
                malas.append(prueba)
            resto = [p for p in faltan if p not in rotas]
            sin_avance = len(resto) == len(parte.pruebas)
            if resto and sin_avance:
                self.otros.append(("%s: %d pruebas no llegaron a correr (salió con %d)" % (parte.paquete, len(resto), estado),
                                   "\n".join(cola)))
            elif estado and not malas and not resto:
                self.otros.append(("%s: el proceso salió con %d sin prueba que falle" % (parte.paquete, estado), "\n".join(cola)))
            self.hechas += 1
        if resto and not sin_avance:
            self.encolar(Parte(parte.paquete, resto, parte.estimado))
        decir("[%d/%d] %s: %d pruebas en %.0f s%s" % (self.hechas, self.total_partes, parte.paquete, len(parte.pruebas),
                                                     time.time() - t, "".join("\n    falla " + p for p in malas)))

    # -- SDK y vet --

    def sdk(self):
        """El SDK de Go es un módulo aparte: ./... no lo alcanza."""
        cwd = os.path.join(self.arbol, "sdk/go")
        env = self.entorno("postgres")
        estado, salida = self.correr(["go", "vet", "./..."], cwd=cwd, env=env)
        if estado:
            self.otros.append(("go vet de sdk/go", salida))
        listadas = self.paso("go test -list de sdk/go", ["go", "test", "-count=1", "-list", ".", "./..."], cwd=cwd, env=env)
        nombres = [l.strip() for l in listadas.splitlines() if NOMBRE.match(l.strip())]
        estado, salida = self.correr(["go", "test", "-count=1", "-json", "./..."], cwd=cwd, env=env)
        lineas = collections.defaultdict(list)
        vistos = 0
        for linea in salida.splitlines():
            try:
                e = json.loads(linea)
            except ValueError:
                continue
            prueba = e.get("Test")
            if not prueba:
                continue
            top = prueba.split("/")[0]
            if e["Action"] == "output":
                lineas[top].append(e["Output"].rstrip("\n"))
            elif e["Action"] in ("pass", "fail", "skip"):
                if e["Action"] == "skip":
                    self.saltadas.append(("sdk/go", prueba, motivo_de(lineas[top])))
                if prueba == top:
                    vistos += 1
                    self.resultados["sdk/go", top] = (e["Action"].upper(), e.get("Elapsed", 0.0))
                    if e["Action"] == "fail":
                        self.salidas["sdk/go", top] = lineas[top]
        self.existen += [("sdk/go", n) for n in nombres]
        if estado and not any(k[0] == "sdk/go" for k in self.salidas):
            self.otros.append(("go test de sdk/go", salida[-5000:]))

    # -- todo --

    def todo(self):
        os.makedirs(self.partes)
        os.makedirs(self.tmp)
        self.paso("PostgreSQL no arranca", ["bash", "scripts/jig/bateria.sh", "--pg", "arrancar"], codigo=3)
        self.paso("scripts/generar.sh", ["bash", "scripts/generar.sh"])
        decir("generado en %.0f s" % (time.time() - self.inicio))
        pkgs, con_sdk = self.paquetes()
        que = ["./" + d for d in sorted(pkgs)] if self.elegidos else ["./..."]
        errores = []

        def lado_sdk():
            try:
                self.sdk()
            except Exception as e:
                errores.append(("sdk/go", repr(e)))

        lado = threading.Thread(target=lado_sdk, daemon=True)
        if con_sdk:
            lado.start()
        # La plantilla migrada, antes que nada: si no, cada parte del principio migra la suya a la vez.
        primero = "internal/dbtest"
        if primero in pkgs:
            del pkgs[primero]
            self.compilar_y_repartir(["./" + primero], [primero])
            self.obrero()
            que = [q for q in que if q != "./" + primero]
        self.compilando = True
        hilos = [threading.Thread(target=self.obrero, daemon=True) for _ in range(self.obreros)]
        for h in hilos:
            h.start()
        if que:
            self.compilar_y_repartir(que, pkgs)
        with self.cerrojo:
            self.compilando = False
            self.cerrojo.notify_all()
        decir("compilado en %.0f s: %d pruebas, %d partes, %d a la vez" % (
            time.time() - self.inicio, len(self.existen), self.total_partes, self.obreros))
        # vet (que además compila lo que no tiene pruebas) va a la vez que las que quedan.
        vet = self.popen(["go", "vet", "-p", str(max(2, self.compila // 2)), "./..."],
                         stdout=open(os.path.join(self.corrida, "vet.log"), "wb"), stderr=subprocess.STDOUT)
        for h in hilos + ([lado] if con_sdk else []):
            while h.is_alive():
                h.join(0.5)  # join sin plazo no deja entrar a las señales
        if self.esperar(vet):
            self.otros.append(("go vet", leer(os.path.join(self.corrida, "vet.log"), "")[-20000:]))
        self.otros += errores

    def guardar_tiempos(self):
        medidos = self.tiempos()
        for (d, t), (estado, segundos) in self.resultados.items():
            if estado != "SKIP":
                medidos["%s %s" % (d, t)] = round(segundos, 2)
        escribir(os.path.join(self.raiz, "tiempos.json"), json.dumps(medidos, sort_keys=True))

    def resumen(self, codigo, por_que):
        esperadas = leer_esperadas(os.path.join(self.arbol, "scripts/jig/saltadas.txt"))
        por_paquete = collections.defaultdict(list)
        for d, t in self.existen:
            por_paquete[d].append(t)
        # La salida de cada fallo y una línea por paquete, como go test: con eso jig busca al culpable.
        for d in sorted(por_paquete):
            malas = [t for t in por_paquete[d] if self.resultados.get((d, t), ("",))[0] == "FAIL"]
            corridas_d = [self.resultados[d, t][1] for t in por_paquete[d] if (d, t) in self.resultados]
            ruta = "jighub/sdk/go" if d == "sdk/go" else "jighub/" + d
            for t in malas:
                lineas = [l for l in self.salidas.get((d, t), []) if not RUIDO.match(l)]
                decir("=== RUN   %s" % t)
                decir("\n".join(l[:600] for l in lineas[-LINEAS_POR_FALLO:]))
                if not any(l.startswith("--- FAIL: %s " % t) for l in lineas[-LINEAS_POR_FALLO:]):
                    decir("--- FAIL: %s (%.2fs)" % (t, self.resultados[d, t][1]))
            if malas:
                decir("FAIL\t%s\t%.3fs" % (ruta, sum(corridas_d)))
            elif len(corridas_d) == len(por_paquete[d]):
                decir("ok  \t%s\t%.3fs" % (ruta, sum(corridas_d)))
        for que, salida in self.otros:
            decir("== falla %s\n%s" % (que, salida))

        inesperadas = [(d, t, m) for d, t, m in self.saltadas
                       if not any(d == ed and fnmatch.fnmatchcase(t, et) for ed, et in esperadas)]
        sin_correr = [k for k in self.existen if k not in self.resultados]
        cuenta = collections.Counter(estado for estado, _ in self.resultados.values())
        fallan = sorted(k for k, v in self.resultados.items() if v[0] == "FAIL")
        decir("\n== resumen")
        if por_que:
            decir("no se completó: %s" % por_que)
        decir("pruebas: existen %d, corridas %d; pasan %d, fallan %d, saltadas %d (más %d subpruebas saltadas)" % (
            len(self.existen), len(self.resultados), cuenta["PASS"], cuenta["FAIL"], cuenta["SKIP"],
            sum(1 for _, t, _ in self.saltadas if "/" in t)))
        for d, t in fallan:
            decir("  falla          %s %s" % (d, t))
        for d, t, m in sorted(inesperadas):
            decir("  saltada de más %s %s: %s" % (d, t, m))
        for d, t in sorted(sin_correr)[:50]:
            decir("  sin correr     %s %s" % (d, t))
        for que, _ in self.otros:
            decir("  falla          %s" % que)
        if self.saltadas:
            decir("saltadas esperadas (scripts/jig/saltadas.txt): %d" % (len(self.saltadas) - len(inesperadas)))
        if not codigo and (fallan or inesperadas or sin_correr or self.otros):
            codigo = 1
        decir("%s en %.0f s" % ("pruebas de lo tocado" if self.elegidos else "batería completa", time.time() - self.inicio))
        decir("resultado: %s; registros en %s" % ("VERDE" if not codigo else "ROJO", self.corrida))
        return codigo

    def limpiar(self):
        with self.cerrojo:
            self.parada = True
            self.cerrojo.notify_all()
            hijos = list(self.hijos)
        for p in hijos:
            matar(p.pid, grupo=True)
        subprocess.run(["bash", "scripts/jig/bateria.sh", "--pg", "tirar"], stdin=subprocess.DEVNULL)
        # Lo que las pruebas dejaran suelto (un jigd, un sshd) lleva la marca de esta corrida en su entorno.
        marca = ("JIGHUB_BATERIA=%s\0" % os.environ.get("JIGHUB_BATERIA", "-")).encode()
        for pid in os.listdir("/proc") if os.path.isdir("/proc") else []:
            if pid.isdigit() and int(pid) != os.getpid():
                try:
                    with open("/proc/%s/environ" % pid, "rb") as f:
                        suelto = marca in f.read()
                except OSError:
                    continue
                if suelto:
                    matar(int(pid))
        for carpeta in (self.tmp, self.bin, os.path.join(self.corrida, "gotmp")):
            borrar(carpeta)


def matar(pid, grupo=False):
    try:
        (os.killpg if grupo else os.kill)(pid, signal.SIGKILL)
    except OSError:
        pass


def borrar(carpeta):
    def forzar(funcion, ruta, _):  # las cachés que dejan algunas pruebas son de solo lectura
        try:
            os.chmod(os.path.dirname(ruta), 0o700)
            os.chmod(ruta, 0o700)
            funcion(ruta)
        except OSError:
            pass

    if os.path.isdir(carpeta):
        shutil.rmtree(carpeta, onerror=forzar)


def en_paralelo(funcion, cosas, obreros):
    import concurrent.futures

    with concurrent.futures.ThreadPoolExecutor(obreros) as hilos:
        return list(hilos.map(funcion, cosas))


def motivo_de(lineas):
    # Lo que dijo t.Skip lleva el archivo y la línea; el resto pueden ser avisos del servidor.
    dichas = [l.strip() for l in lineas if re.match(r"\s+\S+_test\.go:\d+: ", l)]
    if dichas:
        return dichas[-1][:200]
    for l in reversed(lineas):
        s = l.strip()
        if s and not s.startswith(("===", "---")) and not RUIDO.match(s):
            return s[:200]
    return ""


def leer_registro(ruta):
    """Lo que dice el registro de una parte hecha con -test.v=test2json, que marca con ^V las líneas del propio go."""
    empezadas, informes, saltadas = set(), {}, []
    salidas = collections.defaultdict(list)
    cola = collections.deque(maxlen=80)
    actual = ""
    with open(ruta, "rb") as f:
        for cruda in f:
            linea = cruda.decode(errors="replace").rstrip("\n")
            marcada = "\x16" in linea
            linea = linea.replace("\x16", "")
            if not RUIDO.match(linea):
                cola.append(linea[:600])
            informe = marcada and INFORME.search(linea)
            cambio = marcada and CAMBIO.search(linea)
            if informe:
                estado, nombre, segundos = informe.group(1), informe.group(2), float(informe.group(3))
                top = nombre.split("/")[0]
                if estado == "SKIP":
                    saltadas.append((nombre, motivo_de(salidas[top])))
                if nombre == top:
                    informes[top] = (estado, segundos)
                salidas[top].append(linea)
            elif cambio:
                actual = cambio.group(1).split("/")[0]
                empezadas.add(actual)
            elif actual:
                salidas[actual].append(linea)
                if len(salidas[actual]) > 4 * LINEAS_POR_FALLO:
                    del salidas[actual][:LINEAS_POR_FALLO]
    return empezadas, informes, salidas, saltadas, list(cola)


def leer_esperadas(ruta):
    """(paquete, patrón de prueba) de cada línea `paquete Prueba  # porqué`."""
    esperadas = []
    for linea in (leer(ruta, "") or "").splitlines():
        campos = linea.split("#")[0].split()
        if len(campos) == 2:
            esperadas.append((campos[0], campos[1]))
    return esperadas


def motor(corrida, paquetes):
    escribir(os.path.join(corrida, "pid"), str(os.getpid()))

    def senal(numero, _):
        raise Interrumpida()

    for s in (signal.SIGTERM, signal.SIGINT):
        signal.signal(s, senal)
    signal.signal(signal.SIGHUP, signal.SIG_IGN)
    m = Motor(corrida, paquetes)
    codigo, por_que, tiene = 0, "", False
    # Una batería a la vez en la máquina.
    candado = open(os.path.join(os.environ["JIGHUB_PRUEBAS"], "candado"), "a")
    try:
        try:
            fcntl.flock(candado, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except OSError:
            decir("espero: hay otra batería en esta máquina")
            fcntl.flock(candado, fcntl.LOCK_EX)
            m.inicio = time.time()
        tiene = True
        m.todo()
    except Interrumpida:
        codigo, por_que = 130, "interrumpida"
    except Fallo as e:
        codigo, por_que = e.codigo, str(e)
    except Exception as e:
        import traceback

        traceback.print_exc()
        codigo, por_que = 3, "el motor falló: %r" % e
    finally:
        for s in (signal.SIGTERM, signal.SIGINT):
            signal.signal(s, signal.SIG_IGN)
        try:
            if tiene:
                m.limpiar()
                m.guardar_tiempos()
            codigo = m.resumen(codigo, por_que)
        except Exception:
            import traceback

            traceback.print_exc()
            codigo = codigo or 3
        sys.stdout.flush()
        escribir(os.path.join(corrida, "codigo"), str(codigo))
    return codigo


# ---- Contenido ----


def excluido(rel, patrones):
    for p in patrones:
        if p.startswith("/"):
            if fnmatch.fnmatch(rel, p[1:]):
                return True
        elif fnmatch.fnmatch(os.path.basename(rel), p):
            return True
    return False


def huella(carpeta, patrones):
    total = hashlib.sha256()
    patrones = patrones + [".jig", ".git"]
    for raiz, dirs, archivos in os.walk(carpeta):
        base = os.path.relpath(raiz, carpeta)
        base = "" if base == "." else base + "/"
        dirs[:] = sorted(d for d in dirs if not excluido(base + d, patrones))
        enlaces = [d for d in dirs if os.path.islink(os.path.join(raiz, d))]
        for nombre in sorted(archivos + enlaces):
            rel = base + nombre
            if excluido(rel, patrones):
                continue
            ruta = os.path.join(raiz, nombre)
            h = hashlib.sha256()
            try:
                if os.path.islink(ruta):
                    h.update(b"enlace " + os.readlink(ruta).encode(errors="surrogateescape"))
                else:
                    h.update(b"x " if os.access(ruta, os.X_OK) else b"- ")
                    with open(ruta, "rb") as f:
                        for trozo in iter(lambda: f.read(1 << 20), b""):
                            h.update(trozo)
            except OSError:
                h.update(b"ilegible")
            total.update(rel.encode(errors="surrogateescape") + b"\0" + h.digest())
    return total.hexdigest()


# ---- Órdenes ----


def llave(argumentos):
    patrones, resto = [], []
    while argumentos:
        a = argumentos.pop(0)
        if a == "--exclude":
            patrones.append(argumentos.pop(0))
        elif a == "--":
            resto, argumentos = argumentos, []
    texto = "\0".join([huella(".", patrones)] + resto)
    decir(hashlib.sha256(texto.encode(errors="surrogateescape")).hexdigest()[:32])
    return 0


def guarda(destino, binario):
    nombre = os.path.relpath(os.path.realpath("."), os.path.realpath(os.environ["JIGHUB_ARBOL"])).replace("/", "__")
    ruta = os.path.join(destino, nombre)
    a_medias = "%s.%d" % (ruta, os.getpid())  # el motor lo coge en cuanto aparece con su nombre
    try:
        os.link(binario, a_medias)
    except OSError:
        shutil.copy2(binario, a_medias)
    os.replace(a_medias, ruta)
    return 0


def principal(args):
    orden = args.pop(0)
    if orden == "llave":
        return llave(args)
    if orden == "guarda":
        return guarda(args[0], args[1])
    donde = os.path.abspath(args.pop(0))
    if orden == "lanzar":
        return lanzar(donde, args)
    if orden == "motor":
        return motor(donde, args)
    if orden == "parar":
        return parar(donde)
    if orden in ("busca", "adjunta"):
        solo_viva = "--solo-viva" in args
        resto = [a for a in args if a != "--solo-viva"]
        c = buscar(donde, resto[0] if resto else "", solo_viva)
        if not c:
            return 100
        if orden == "busca":
            return 0
        decir("batería %s en %s%s" % (os.path.basename(c), os.uname()[1], "" if viva(c) else " (ya terminada)"))
        return seguir(c)
    decir(__doc__)
    return 2


if __name__ == "__main__":
    sys.exit(principal(sys.argv[1:]))
