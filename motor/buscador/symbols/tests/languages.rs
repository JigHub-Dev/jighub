//! One hand-written sample per language, with exact lines and parents.

use find_symbols::Kind::*;
use find_symbols::{Kind, Lang, Parser, Status};

/// name, kind, start, name line, end, parent name.
type Want = (&'static str, Kind, u32, u32, u32, Option<&'static str>);

fn check(lang: Lang, src: &str, want: &[Want]) {
    let mut parser = Parser::new();
    let defs = parser.defs(lang, src.as_bytes());
    let got: Vec<_> = defs
        .iter()
        .map(|d| {
            let parent = d.parent.map(|p| defs[p as usize].name.as_str());
            (d.name.as_str(), d.kind, d.start_line, d.name_line, d.end_line, parent)
        })
        .collect();
    assert_eq!(got, want, "{lang:?}");
    assert_ne!(parser.status(), Status::Exhausted);
}

#[test]
fn rust() {
    let src = r##"//! Crate docs.

/// Doc of Store.
#[derive(Debug)]
pub struct Store {
    path: String,
}

impl Store {
    // Opens it.
    pub fn open() -> Self {
        fn helper() -> u8 {
            1
        }
        todo!()
    }
}

mod inner {
    pub trait Read {
        /// One byte.
        fn read(&self) -> u8;
    }
    pub enum Mode { Fast }
}
const MAX: u8 = 1;
macro_rules! m {
    () => {};
}
"##;
    let want = [
        ("Store", Struct, 3, 5, 7, None),
        ("path", Field, 6, 6, 6, Some("Store")),
        ("open", Method, 10, 11, 16, None),
        ("helper", Function, 12, 12, 14, Some("open")),
        ("inner", Module, 19, 19, 25, None),
        ("Read", Trait, 20, 20, 23, Some("inner")),
        ("read", Method, 21, 22, 22, Some("Read")),
        ("Mode", Enum, 24, 24, 24, Some("inner")),
        ("Fast", Const, 24, 24, 24, Some("Mode")),
        ("MAX", Const, 26, 26, 26, None),
        ("m", Macro, 27, 27, 29, None),
    ];
    check(Lang::Rust, src, &want);
}

#[test]
fn go() {
    let src = r##"package main

const Max = 3

var (
	a, b = 1, 2
)

// Server does it.
type Server struct {
	addr string
}

type Reader interface {
	Read() int
}

type ID = string

// Run runs.
func (s *Server) Run() {
	x := func() {}
	x()
}

func main() {
	var local int
	_ = local
}
"##;
    let want = [
        ("Max", Const, 3, 3, 3, None),
        ("a", Var, 6, 6, 6, None),
        ("b", Var, 6, 6, 6, None),
        ("Server", Struct, 9, 10, 12, None),
        ("addr", Field, 11, 11, 11, Some("Server")),
        ("Reader", Interface, 14, 14, 16, None),
        ("Read", Method, 15, 15, 15, Some("Reader")),
        ("ID", Type, 18, 18, 18, None),
        ("Run", Method, 20, 21, 24, None),
        ("main", Function, 26, 26, 29, None),
    ];
    check(Lang::Go, src, &want);
}

#[test]
fn c() {
    let src = r##"#include <stdio.h>

#define MAX 10
#define SQ(x) \
	((x) * (x))

/* A point. */
struct point {
	int x;
	char *name;
};

typedef struct {
	int y;
} box_t;

struct point;
int proto(int a);
extern void other(void);
int (*handler)(int);

/*
 * Adds.
 */
static inline int
add(int a, int b)
{
	struct point p;
	return a + b;
}

char *dup_name(const char *s) { return 0; }

enum color { RED };
"##;
    let want = [
        ("MAX", Macro, 3, 3, 3, None),
        ("SQ", Macro, 4, 4, 5, None),
        ("point", Struct, 7, 8, 11, None),
        ("x", Field, 9, 9, 9, Some("point")),
        ("name", Field, 10, 10, 10, Some("point")),
        ("box_t", Type, 13, 15, 15, None),
        ("y", Field, 14, 14, 14, Some("box_t")),
        ("add", Function, 22, 26, 30, None),
        ("dup_name", Function, 32, 32, 32, None),
        ("color", Enum, 34, 34, 34, None),
        ("RED", Const, 34, 34, 34, Some("color")),
    ];
    check(Lang::C, src, &want);
}

#[test]
fn cpp() {
    let src = r##"namespace app {

// A shape.
template <typename T>
class Shape {
public:
    Shape() {}
    ~Shape() {}
    virtual int area() = 0;
    T twice(T v) {
        return v + v;
    }
    bool operator==(const Shape &o) const { return true; }
};

int helper(int);

}

void app::Widget::draw()
{
}

class Fwd;
"##;
    let want = [
        ("app", Module, 1, 1, 18, None),
        ("Shape", Class, 3, 5, 14, Some("app")),
        ("Shape", Method, 7, 7, 7, Some("Shape")),
        ("~Shape", Method, 8, 8, 8, Some("Shape")),
        ("twice", Method, 10, 10, 12, Some("Shape")),
        ("operator==", Method, 13, 13, 13, Some("Shape")),
        ("draw", Method, 20, 20, 22, None),
    ];
    check(Lang::Cpp, src, &want);
}

#[test]
fn python() {
    let src = r##"import os

LIMIT = 3

class A:
    size = 1

    # Says hi.
    @staticmethod
    def hi():
        def inner():
            pass
        return inner

# Top.
async def main():
    x = 1
"##;
    let want = [
        ("LIMIT", Const, 3, 3, 3, None),
        ("A", Class, 5, 5, 13, None),
        ("size", Field, 6, 6, 6, Some("A")),
        ("hi", Method, 8, 10, 13, Some("A")),
        ("inner", Function, 11, 11, 12, Some("hi")),
        ("main", Function, 15, 16, 17, None),
    ];
    check(Lang::Python, src, &want);
}

#[test]
fn javascript() {
    let src = r##"const LIMIT = 3;

/**
 * Greets.
 */
export function greet(name) {
  const local = 1;
  return name;
}

class Box {
  constructor() {}
  // Opens.
  open() {
    const cb = () => {
      return 1;
    };
  }
}

export const run = async () => {
  greet('x');
};
"##;
    let want = [
        ("LIMIT", Const, 1, 1, 1, None),
        ("greet", Function, 3, 6, 9, None),
        ("Box", Class, 11, 11, 19, None),
        ("constructor", Method, 12, 12, 12, Some("Box")),
        ("open", Method, 13, 14, 18, Some("Box")),
        ("cb", Function, 15, 15, 17, Some("open")),
        ("run", Function, 21, 21, 23, None),
    ];
    check(Lang::JavaScript, src, &want);
}

#[test]
fn typescript() {
    let src = r##"export interface Shape {
  area(): number;
  name: string;
}

type Id = string;

export enum Color { Red }

namespace NS {
  export abstract class Base<T> {
    private size: number = 0;
    abstract draw(): void;
    // Grows.
    @log
    grow(by: T): void {
    }
  }
}

export default function make(): Shape {
  return null;
}
"##;
    let want = [
        ("Shape", Interface, 1, 1, 4, None),
        ("area", Method, 2, 2, 2, Some("Shape")),
        ("name", Field, 3, 3, 3, Some("Shape")),
        ("Id", Type, 6, 6, 6, None),
        ("Color", Enum, 8, 8, 8, None),
        ("NS", Module, 10, 10, 19, None),
        ("Base", Class, 11, 11, 18, Some("NS")),
        ("size", Field, 12, 12, 12, Some("Base")),
        ("draw", Method, 13, 13, 13, Some("Base")),
        ("grow", Method, 14, 16, 17, Some("Base")),
        ("make", Function, 21, 21, 23, None),
    ];
    check(Lang::TypeScript, src, &want);
}

#[test]
fn tsx() {
    let src = r##"type Props = { a: number };

// The view.
export const View = (p: Props) => {
  return <div className="x">{p.a}</div>;
};

function App() {
  return <View a={1} />;
}
"##;
    let want = [
        ("Props", Type, 1, 1, 1, None),
        ("a", Field, 1, 1, 1, Some("Props")),
        ("View", Function, 3, 4, 6, None),
        ("App", Function, 8, 8, 10, None),
    ];
    check(Lang::Tsx, src, &want);
}

#[test]
fn java() {
    let src = r##"package x;

/** A thing. */
@Deprecated
public class Thing {
    private int size;

    public Thing() {}

    @Override
    public String toString() {
        return "";
    }

    interface Inner {
        void go();
    }

    enum E { ONE }
}
"##;
    let want = [
        ("Thing", Class, 3, 5, 20, None),
        ("size", Field, 6, 6, 6, Some("Thing")),
        ("Thing", Method, 8, 8, 8, Some("Thing")),
        ("toString", Method, 10, 11, 13, Some("Thing")),
        ("Inner", Interface, 15, 15, 17, Some("Thing")),
        ("go", Method, 16, 16, 16, Some("Inner")),
        ("E", Enum, 19, 19, 19, Some("Thing")),
        ("ONE", Const, 19, 19, 19, Some("E")),
    ];
    check(Lang::Java, src, &want);
}

#[test]
fn csharp() {
    let src = r##"namespace App
{
    /// <summary>Doc.</summary>
    [Serializable]
    public class Repo
    {
        private int count;
        public string Name { get; set; }

        public Repo() {}

        public void Save()
        {
            void Local() {}
        }
    }

    public struct P {}
    public record R(int A);
    public delegate void Done();
}
"##;
    let want = [
        ("App", Module, 1, 1, 21, None),
        ("Repo", Class, 3, 5, 16, Some("App")),
        ("count", Field, 7, 7, 7, Some("Repo")),
        ("Name", Field, 8, 8, 8, Some("Repo")),
        ("Repo", Method, 10, 10, 10, Some("Repo")),
        ("Save", Method, 12, 12, 15, Some("Repo")),
        ("Local", Function, 14, 14, 14, Some("Save")),
        ("P", Struct, 18, 18, 18, Some("App")),
        ("R", Class, 19, 19, 19, Some("App")),
        ("Done", Type, 20, 20, 20, Some("App")),
    ];
    check(Lang::CSharp, src, &want);
}

#[test]
fn ruby() {
    let src = r##"module Shop
  RATE = 2

  # A cart.
  class Cart
    # Adds.
    def add(item)
      item
    end

    def self.build
    end
  end
end
"##;
    let want = [
        ("Shop", Module, 1, 1, 14, None),
        ("RATE", Const, 2, 2, 2, Some("Shop")),
        ("Cart", Class, 4, 5, 13, Some("Shop")),
        ("add", Method, 6, 7, 9, Some("Cart")),
        ("build", Method, 11, 11, 12, Some("Cart")),
    ];
    check(Lang::Ruby, src, &want);
}

#[test]
fn php() {
    let src = r##"<?php
namespace App;

/** Doc. */
class User {
    const MAX = 1;
    private $name;

    public function name() {
        return $this->name;
    }
}

trait Loud {}

function boot() {
}
"##;
    let want = [
        ("App", Module, 2, 2, 2, None),
        ("User", Class, 4, 5, 12, None),
        ("MAX", Const, 6, 6, 6, Some("User")),
        ("name", Field, 7, 7, 7, Some("User")),
        ("name", Method, 9, 9, 11, Some("User")),
        ("Loud", Trait, 14, 14, 14, None),
        ("boot", Function, 16, 16, 17, None),
    ];
    check(Lang::Php, src, &want);
}

#[test]
fn bash() {
    let src = r##"#!/bin/bash
ROOT=/tmp

# Builds.
build() {
  local x=1
  inner() {
    :
  }
}

function clean {
  :
}
"##;
    let want = [
        ("ROOT", Var, 2, 2, 2, None),
        ("build", Function, 4, 5, 10, None),
        ("inner", Function, 7, 7, 9, Some("build")),
        ("clean", Function, 12, 12, 14, None),
    ];
    check(Lang::Bash, src, &want);
}

#[test]
fn lua() {
    let src = r##"local M = {}

-- Opens.
function M.open(path)
  local function helper()
    return 1
  end
end

function M:close()
end

M.run = function()
end
"##;
    let want = [
        ("open", Function, 3, 4, 8, None),
        ("helper", Function, 5, 5, 7, Some("open")),
        ("close", Method, 10, 10, 11, None),
        ("run", Function, 13, 13, 14, None),
    ];
    check(Lang::Lua, src, &want);
}

#[test]
fn zig() {
    let src = r##"const std = @import("std");

/// A point.
pub const Point = struct {
    x: i32,

    pub fn len(self: Point) i32 {
        return self.x;
    }
};

pub fn main() void {
    var local: u8 = 0;
    _ = local;
}
"##;
    let want = [
        ("std", Const, 1, 1, 1, None),
        ("Point", Struct, 3, 4, 10, None),
        ("x", Field, 5, 5, 5, Some("Point")),
        ("len", Method, 7, 7, 9, Some("Point")),
        ("main", Function, 12, 12, 15, None),
    ];
    check(Lang::Zig, src, &want);
}

#[test]
fn kotlin() {
    let src = r##"package app

const val MAX = 3
var count = 0

/** A shape. */
interface Shape {
    fun area(): Int
}

typealias Id = String

enum class Color { RED }

@Deprecated("x")
class Box(val size: Int) : Shape {
    private var hits = 0

    // Counts.
    override fun area(): Int {
        val local = size
        return local
    }

    companion object Factory {
        fun make(): Box = Box(1)
    }
}

object Registry

fun String.shout(): String {
    val upper = uppercase()
    return upper
}
"##;
    let want = [
        ("MAX", Const, 3, 3, 3, None),
        ("count", Var, 4, 4, 4, None),
        ("Shape", Interface, 6, 7, 9, None),
        ("area", Method, 8, 8, 8, Some("Shape")),
        ("Id", Type, 11, 11, 11, None),
        ("Color", Enum, 13, 13, 13, None),
        ("RED", Const, 13, 13, 13, Some("Color")),
        ("Box", Class, 15, 16, 28, None),
        ("size", Field, 16, 16, 16, Some("Box")),
        ("hits", Field, 17, 17, 17, Some("Box")),
        ("area", Method, 19, 20, 23, Some("Box")),
        ("Factory", Class, 25, 25, 27, Some("Box")),
        ("make", Method, 26, 26, 26, Some("Factory")),
        ("Registry", Class, 30, 30, 30, None),
        ("shout", Function, 32, 32, 35, None),
    ];
    check(Lang::Kotlin, src, &want);
}

#[test]
fn swift() {
    let src = r##"import Foundation

let limit = 3
var total = 0

/// A shape.
protocol Shape {
    var name: String { get }
    func area() -> Int
}

typealias Id = String

enum Color {
    case red, green
}

@available(macOS 13, *)
final class Box: Shape {
    let name = "box"

    init() {}

    // Counts.
    func area() -> Int {
        let local = 1
        return local
    }
}

struct Point {
    var x: Int
}

actor Store {}

extension Point {
    func norm() -> Int { x }
}

func main() {
    var inner = 0
    inner += 1
}
"##;
    let want = [
        ("limit", Const, 3, 3, 3, None),
        ("total", Var, 4, 4, 4, None),
        ("Shape", Interface, 6, 7, 10, None),
        ("name", Field, 8, 8, 8, Some("Shape")),
        ("area", Method, 9, 9, 9, Some("Shape")),
        ("Id", Type, 12, 12, 12, None),
        ("Color", Enum, 14, 14, 16, None),
        ("green", Const, 15, 15, 15, Some("Color")),
        ("red", Const, 15, 15, 15, Some("Color")),
        ("Box", Class, 18, 19, 29, None),
        ("name", Field, 20, 20, 20, Some("Box")),
        ("init", Method, 22, 22, 22, Some("Box")),
        ("area", Method, 24, 25, 28, Some("Box")),
        ("Point", Struct, 31, 31, 33, None),
        ("x", Field, 32, 32, 32, Some("Point")),
        ("Store", Class, 35, 35, 35, None),
        ("Point", Class, 37, 37, 39, None),
        ("norm", Method, 38, 38, 38, Some("Point")),
        ("main", Function, 41, 41, 44, None),
    ];
    check(Lang::Swift, src, &want);
}

#[test]
fn templ() {
    let src = r##"package views

const Title = "x"

type Page struct {
	Name string
}

// Hello greets.
templ Hello(name string) {
	<div>{ name }</div>
}

templ (p Page) Body() {
	{{ local := 1 }}
	<p>{ p.Name }</p>
}

css red() {
	color: red;
}

script ping(a string) {
	console.log(a);
}

func helper() int {
	inner := 1
	return inner
}
"##;
    let want = [
        ("Title", Const, 3, 3, 3, None),
        ("Page", Struct, 5, 5, 7, None),
        ("Name", Field, 6, 6, 6, Some("Page")),
        ("Hello", Function, 9, 10, 12, None),
        ("Body", Method, 14, 14, 17, None),
        ("red", Function, 19, 19, 21, None),
        ("ping", Function, 23, 23, 25, None),
        ("helper", Function, 27, 27, 30, None),
    ];
    check(Lang::Templ, src, &want);
}
