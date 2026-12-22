package symbols

import (
	"fmt"
	"strings"
	"testing"
)

// fmtSyms deja cada símbolo en una línea «tipo nombre@línea[ ámbito]» para comparar con tablas.
func fmtSyms(ss []Symbol) []string {
	var out []string
	for _, s := range ss {
		t := fmt.Sprintf("%s %s@%d", s.Kind, s.Name, s.Line)
		if s.Scope != "" {
			t += " in " + s.Scope
		}
		out = append(out, t)
	}
	return out
}

func check(t *testing.T, lang, src string, want ...string) {
	t.Helper()
	got := fmtSyms(Extract(lang, []byte(src)))
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("%s\n--- obtenido\n%s\n--- esperado\n%s", lang, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestGo(t *testing.T) {
	check(t, Go, `package a

import "fmt"

// Foo no es func Bar() {}
const (
	A = 1
	b, c = 2, 3
)

var X int

type Server struct {
	Name string
}

type Doer interface{ Do() }

type ID string

type Alias = ID

func New() *Server { return nil }

func (s *Server) Start(a int) error {
	const local = 1
	return nil
}

func (g Gen[T]) Map() {}

func main() {
	s := "func fake() {}"
	fmt.Println(s)
}
`,
		"const A@7", "const b@8", "const c@8", "var X@11", "struct Server@13", "interface Doer@17", "type ID@19", "type Alias@21",
		"func New@23", "method Start@25 in Server", "method Map@30 in Gen", "func main@32")
}

func TestGoColumnAndSig(t *testing.T) {
	ss := Extract(Go, []byte("package a\n\nfunc (s *Server) Start(a int) error {\n\treturn nil\n}\n"))
	if len(ss) != 1 || ss[0].Col != 18 || ss[0].Sig != "func (s *Server) Start(a int) error" {
		t.Fatalf("%+v", ss)
	}
	// con caracteres no ASCII antes del nombre la columna cuenta caracteres
	ss = Extract(Go, []byte("package a\n\nvar ñandú, ñu = 1, 2\n"))
	if len(ss) != 2 || ss[1].Name != "ñu" || ss[1].Col != 12 {
		t.Fatalf("%+v", ss)
	}
}

func TestGoSyntaxErrorKeepsWhatParsed(t *testing.T) {
	ss := Extract(Go, []byte("package a\n\nfunc Ok() {}\n\nfunc Roto( {\n"))
	if len(ss) == 0 || ss[0].Name != "Ok" {
		t.Fatalf("%+v", ss)
	}
}

func TestPython(t *testing.T) {
	check(t, Python, `import os

MAX_SIZE = 10
name: str = "x"
# def comentario(): pass
"""
def en_docstring(): pass
"""

def top(a, b=1):
    def anidada():
        pass
    return a

async def corre():
    x = 1

class Base(object):
    LIMITE = 3

    def __init__(self):
        self.x = 1

    async def go(self):
        pass

    class Interna:
        def metodo(self): pass

x = foo(
    a=1,
    b=2,
)
`,
		"const MAX_SIZE@3", "var name@4", "func top@10", "func corre@15", "class Base@18", "method __init__@21 in Base", "method go@24 in Base",
		"class Interna@27 in Base", "method metodo@28 in Base.Interna", "var x@30")
}

func TestJavaScript(t *testing.T) {
	check(t, JavaScript, `import x from 'y'
// function comentada() {}
/* class Fantasma {} */
const s = "function enCadena() {}"
export const API = 'https://x'
export let contador = 0
var viejo

export default class Cuenta extends Base {
  static total = 0
  constructor(a) {
    this.a = a
    if (a) { foo() }
  }
  async depositar(n) {
    return n
  }
  get saldo() { return 1 }
  #privado = () => 1
  static crear() {}
}

function normal(a, b) {
  const dentro = 1
  return a
}

export async function* gen() {}

const flecha = (a, b) => {
  return a
}
const asinc = async x => x
const objeto = {
  metodo() {},
}
exports.util = function () {}
`,
		"const s@4", "const API@5", "var contador@6", "var viejo@7", "class Cuenta@9", "method constructor@11 in Cuenta", "method depositar@15 in Cuenta", "method saldo@18 in Cuenta",
		"method #privado@19 in Cuenta", "method crear@20 in Cuenta", "func normal@23", "func gen@28", "func flecha@30", "func asinc@33", "const objeto@34", "var util@37")
}

func TestTypeScript(t *testing.T) {
	check(t, TypeScript, `export interface Opciones<T> {
  nombre: string
  correr(x: number): void
}
export type Id = string | number
type Fn<T> = (x: T) => void
export enum Color { Rojo, Verde }
declare namespace Util {
  function ayuda(): void
}
export abstract class Repo<T> implements Base {
  private readonly items: T[] = []
  public async buscar(id: Id): Promise<T | undefined> {
    return undefined
  }
  protected abstract guardar(t: T): void
}
export const handler = async (req: Request): Promise<Response> => {
  return new Response()
}
`,
		"interface Opciones@1", "method correr@3 in Opciones", "type Id@5", "type Fn@6", "enum Color@7", "module Util@8", "func ayuda@9 in Util", "class Repo@11", "method buscar@13 in Repo",
		"method guardar@16 in Repo", "func handler@18")
}

func TestRust(t *testing.T) {
	check(t, Rust, `//! docs con fn comentada() {}
use std::fmt;

pub const MAX: usize = 10;
static mut CONTADOR: u32 = 0;

#[derive(Debug)]
pub struct Punto {
    x: f64,
}
struct Unidad;
pub struct Tupla(i32);

pub enum Forma {
    Circulo(f64),
}

pub trait Dibuja {
    fn dibuja(&self);
    type Salida;
}

impl<T: Into<String>> Dibuja for Punto<T> {
    fn dibuja(&self) {
        let c = 'a';
        let s = "fn falsa() {}";
    }
}

impl Punto {
    pub fn nuevo() -> Self {
        fn interna() {}
        Punto { x: 0.0 }
    }
    pub(crate) async fn tarea(&self) {}
}

pub fn libre<'a>(x: &'a str) -> &'a str { x }
pub unsafe extern "C" fn ffi() {}

mod interior {
    pub fn dentro() {}
}

macro_rules! mi_macro {
    () => {};
}
type Alias = Vec<u8>;
`,
		"const MAX@4", "const CONTADOR@5", "struct Punto@8", "struct Unidad@11", "struct Tupla@12", "enum Forma@14", "trait Dibuja@18", "method dibuja@19 in Dibuja",
		"type Salida@20 in Dibuja", "method dibuja@24 in Punto", "method nuevo@31 in Punto", "method tarea@35 in Punto", "func libre@38", "func ffi@39", "module interior@41",
		"func dentro@42 in interior", "macro mi_macro@45", "type Alias@48")
}

func TestC(t *testing.T) {
	check(t, C, `#include <stdio.h>
#define MAX 10
#define SUMA(a, b) \
    ((a) + (b))
// int comentada(void) {}
typedef int (*callback)(int);
typedef unsigned long ulong;
typedef struct {
    int x;
} Punto;
typedef struct Nodo {
    struct Nodo *sig;
} Nodo;
struct config {
    int n;
};
enum color { ROJO, VERDE };
static const int LIMITE = 3;

int suma(int a, int b);

static int
interna(int x)
{
    return foo(x);
}

int resta(int a, int b) {
    int r = a - b;
    if (r > 0) { return r; }
    return r;
}

char *copia(const char *s) {
    return strdup(s);
}
extern "C" {
void ffi(void);
}
TEST(algo) {
}
`,
		"macro MAX@2", "macro SUMA@3", "type callback@6", "type ulong@7", "type Punto@10", "struct Nodo@11", "struct config@14", "enum color@17", "const LIMITE@18",
		"func suma@20", "func interna@23", "func resta@28", "func copia@34", "func ffi@38")
}

func TestCpp(t *testing.T) {
	check(t, Cpp, `#pragma once
namespace app::util {
template <typename T>
class Caja : public Base {
public:
    Caja();
    ~Caja();
    void poner(const T& v) const;
    static int contar() { return 0; }
    int valor = foo(1);
private:
    T dato;
};

struct Par { int a; };

int Caja::lee(int x) {
    return x;
}
Caja::Caja() {}
}
namespace {
void oculta() {}
}
`,
		"module util@2 in app", "class Caja@4 in util", "method Caja@6 in util.Caja", "method ~Caja@7 in util.Caja", "method poner@8 in util.Caja", "method contar@9 in util.Caja",
		"struct Par@15 in util", "func lee@17 in Caja", "func Caja@20 in Caja", "func oculta@23")
}

func TestJava(t *testing.T) {
	check(t, Java, `package app;

import java.util.List;

/** class Falsa {} */
@Entity
public class Cuenta<T> extends Base implements Algo {
    public static final int MAX = 10;
    private Map<String, List<Integer>> mapa = new HashMap<>();

    public Cuenta(String nombre) {
        super();
        if (nombre != null) { log(nombre); }
    }

    @Override
    public synchronized <R> R aplicar(Function<T, R> f, int... xs) throws Exception {
        return f.apply(null);
    }

    private static void ayuda() {}

    enum Estado { ABIERTA("a"), CERRADA("c"); Estado(String s) {} }

    interface Visitante { void visita(Cuenta c); }
}
record Par(int a, int b) {}
`,
		"class Cuenta@7", "const MAX@8 in Cuenta", "method Cuenta@11 in Cuenta", "method aplicar@17 in Cuenta", "method ayuda@21 in Cuenta", "enum Estado@23 in Cuenta",
		"interface Visitante@25 in Cuenta", "class Par@27")
}

func TestKotlin(t *testing.T) {
	check(t, Kotlin, `package app

const val VERSION = "1"
val global = 1
typealias Mapa = Map<String, Int>

data class Usuario(val nombre: String)

interface Repo {
    fun busca(id: Int): Usuario?
}

object Registro {
    fun registra(u: Usuario) {}
}

class Servicio(private val repo: Repo) : Base() {
    companion object {
        const val TOPE = 3
        fun crea() = Servicio(x)
    }
    override suspend fun <T> corre(f: () -> T): T = f()
    private fun String.extra() {}
}
fun principal(args: Array<String>) {
    val local = 1
}
`,
		"const VERSION@3", "var global@4", "type Mapa@5", "class Usuario@7", "interface Repo@9", "method busca@10 in Repo", "class Registro@13", "method registra@14 in Registro",
		"class Servicio@17", "const TOPE@19 in Servicio", "method crea@20 in Servicio", "method corre@22 in Servicio", "method extra@23 in Servicio", "func principal@25")
}

func TestSwift(t *testing.T) {
	check(t, Swift, `import Foundation

let constante = 1
var global = 2
typealias Mapa = [String: Int]

public protocol Dibuja {
    func dibuja()
}

struct Punto: Dibuja {
    var x: Double
    init(x: Double) { self.x = x }
    mutating func mueve(a: Double) { x += a }
    static func origen() -> Punto { Punto(x: 0) }
    func dibuja() {}
}

extension Punto {
    func extra() {}
}

final class Controlador: NSObject {
    @objc private func toca() {}
}

enum Modo { case a, b }

func libre() {
    let local = 1
}
`,
		"const constante@3", "var global@4", "type Mapa@5", "interface Dibuja@7", "method dibuja@8 in Dibuja", "struct Punto@11", "method init@13 in Punto", "method mueve@14 in Punto",
		"method origen@15 in Punto", "method dibuja@16 in Punto", "method extra@20 in Punto", "class Controlador@23", "method toca@24 in Controlador", "enum Modo@27", "func libre@29")
}

func TestPHP(t *testing.T) {
	check(t, PHP, `<?php
namespace App\Models;

use Foo\Bar;

// function comentada() {}
const VERSION = '1';

interface Repo { public function busca($id); }

abstract class Usuario extends Base
{
    public const ROL = 'x';
    private static $n = 0;

    public function __construct(private string $nombre) {}

    public static function crea(): static { return new static(); }
}

trait Saluda {
    function hola() { echo "function falsa()"; }
}

function libre($a) {
    return $a;
}
enum Palo: string { case A = 'a'; }
`,
		"module App\\Models@2", "const VERSION@7", "interface Repo@9", "class Usuario@11", "const ROL@13 in Usuario",
		"method __construct@16 in Usuario", "method crea@18 in Usuario", "trait Saluda@21", "method hola@22 in Saluda",
		"func libre@25", "enum Palo@28")
}

func TestRuby(t *testing.T) {
	check(t, Ruby, `require 'x'
# def comentada; end

VERSION = "1.0"

module Util
  LIMITE = 5

  class Cuenta < Base
    attr_reader :saldo

    def initialize(n)
      @n = n
      TEMP = 1
    end

    def self.crea
      new(1)
    end

    private def oculto?; true; end

    class << self
      def otra; end
    end
  end

  def ayuda
  end
end

def suelta(a)
end
`,
		"const VERSION@4", "module Util@6", "const LIMITE@7 in Util", "class Cuenta@9 in Util", "method initialize@12 in Util.Cuenta", "method crea@17 in Util.Cuenta",
		"method oculto?@21 in Util.Cuenta", "method otra@24 in Util.Cuenta", "method ayuda@28 in Util", "func suelta@32")
}

func TestShell(t *testing.T) {
	check(t, Shell, `#!/bin/bash
# función_falsa() {}
set -e
readonly RAIZ="$(pwd)"
export DESTINO=/tmp
nombre=bajo
echo "$# args ${#x}"

construye() {
  local X=1
  echo "${X}"
}

function despliega {
  construye
}
if [ -f x ]; then echo "construye() {"; fi
`,
		"const RAIZ@4", "var DESTINO@5", "func construye@9", "func despliega@14")
}

func TestTempl(t *testing.T) {
	check(t, Templ, `package web

import "fmt"

type ProjectVM struct {
	Name string
}

const Max = 3

func (vm ProjectVM) Title() string { return fmt.Sprint(vm.Name) }

func helper(a int) int { return a }

templ filePage(vm ProjectVM) {
	<div>{ vm.Name }</div>
}

templ (vm ProjectVM) cuerpo() {
	<p>hola</p>
}

css barra() {
	color: red;
}
`,
		"type ProjectVM@5", "const Max@9", "method Title@11 in ProjectVM", "func helper@13", "templ filePage@15", "templ cuerpo@19", "templ barra@23")
}

func TestIdents(t *testing.T) {
	src := "package a\n\n// foo en comentario\nfunc A() { foo(\"foo\"); bar() }\n"
	ids := Idents(Go, []byte(src))
	if got := strings.Join(Words(ids), ","); got != "A,a,bar,foo,func_" && got != "A,a,bar,foo" {
		t.Errorf("Go: %s", got)
	}
	ids = Idents(Python, []byte("# foo\nx = foo(\"foo\")  # bar\nbaz(x)\n"))
	if got := strings.Join(Words(ids), ","); got != "baz,foo,x" {
		t.Errorf("Python: %s", got)
	}
	// posición de cada aparición
	ids = Idents(JavaScript, []byte("a.b(c)\n  b()"))
	var pos []string
	for _, id := range ids {
		if id.Name == "b" {
			pos = append(pos, fmt.Sprintf("%d:%d", id.Line, id.Col))
		}
	}
	if strings.Join(pos, " ") != "1:3 2:3" {
		t.Errorf("posiciones: %v", pos)
	}
}

func TestSkip(t *testing.T) {
	cases := []struct {
		path string
		src  string
		want string
	}{
		{"a.go", "package a\n", ""},
		{"a_templ.go", "package a\n", "generado"},
		{"web/dist/app.js", "x", "generado"},
		{"a.js", strings.Repeat("a", 2<<20), "grande"},
		{"a.js", strings.Repeat("var a=1;", 600), "minificado"},
		{"a.go", "// Code generated by x. DO NOT EDIT.\npackage a\n", ""},
		{"internal/store/q.sql.go", "package a\n", ""},
		{"vendor/x/a.go", "package a\n", "generado"},
		{"a.c", "\xff\xfe", "binario"},
	}
	for _, c := range cases {
		if got := Skip(c.path, []byte(c.src)); got != c.want {
			t.Errorf("%s: %q, quería %q", c.path, got, c.want)
		}
	}
}

func TestLangOf(t *testing.T) {
	for p, want := range map[string]string{"a/b.GO": Go, "x.tsx": TypeScript, "Makefile": "", "a.h": C, "a.hpp": Cpp, "a.templ": Templ, "x.kt": Kotlin, "x.md": ""} {
		if got := LangOf(p); got != want {
			t.Errorf("%s: %q", p, got)
		}
	}
}

func TestMaskKeepsPositions(t *testing.T) {
	src := "a /* x\ny */ b \"s\\\"t\" c // d\ne 'x' f"
	m := mask(src, maskC)
	if len(m) != len(src) || strings.Count(m, "\n") != strings.Count(src, "\n") {
		t.Fatalf("largo o saltos distintos: %q", m)
	}
	if strings.Fields(m)[0] != "a" || strings.Join(strings.Fields(m), " ") != "a b c e f" {
		t.Errorf("%q", m)
	}
}

func bigGo() []byte {
	var b strings.Builder
	b.WriteString("package a\n\n")
	for i := 0; b.Len() < 5000*38; i++ {
		fmt.Fprintf(&b, "func F%d(a int, b string) error { return helper(a, b) }\n", i)
	}
	return []byte(b.String())
}

func BenchmarkExtractGo5000(b *testing.B) {
	src := bigGo()
	for i := 0; i < b.N; i++ {
		Extract(Go, src)
		Words(Idents(Go, src))
	}
}

func BenchmarkExtractJS5000(b *testing.B) {
	var sb strings.Builder
	for i := 0; sb.Len() < 5000*38; i++ {
		fmt.Fprintf(&sb, "export function f%d(a, b) { return helper(a, b) } // f%d\n", i, i)
	}
	src := []byte(sb.String())
	for i := 0; i < b.N; i++ {
		Extract(JavaScript, src)
		Words(Idents(JavaScript, src))
	}
}

func TestCRLFAndEmpty(t *testing.T) {
	check(t, Python, "def a():\r\n    pass\r\n\r\nclass B:\r\n    def c(self): pass\r\n", "func a@1", "class B@4", "method c@5 in B")
	for _, l := range Langs {
		if got := Extract(l, nil); len(got) != 0 {
			t.Errorf("%s vacío: %v", l, got)
		}
		_ = Idents(l, []byte("\n\n"))
	}
}
