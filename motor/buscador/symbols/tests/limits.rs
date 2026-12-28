//! Caps and garbage.

use std::time::Duration;

use find_symbols::{Kind, Lang, Limits, Parser, Status};

/// What this thread has worked: unlike the clock, a busy machine does not add to it.
fn worked() -> Duration {
    let mut t = libc::timespec { tv_sec: 0, tv_nsec: 0 };
    // SAFETY: `t` is a valid `timespec` to write to.
    assert_eq!(unsafe { libc::clock_gettime(libc::CLOCK_THREAD_CPUTIME_ID, &mut t) }, 0);
    Duration::new(t.tv_sec as u64, t.tv_nsec as u32)
}

/// Every query compiles against its grammar.
#[test]
fn empty_file_in_every_language() {
    for lang in Lang::ALL {
        let mut p = Parser::new();
        assert!(p.defs(lang, b"").is_empty(), "{lang:?}");
        assert_eq!(p.status(), Status::Complete, "{lang:?}");
    }
}

#[test]
fn languages_from_names() {
    for (path, line, want) in [
        ("a/b.rs", "", Some(Lang::Rust)),
        ("x.h", "", Some(Lang::Header)),
        ("x.hpp", "", Some(Lang::Cpp)),
        ("x.tsx", "", Some(Lang::Tsx)),
        ("run", "#!/usr/bin/env -S python3 -u", Some(Lang::Python)),
        ("run", "#!/bin/sh", Some(Lang::Bash)),
        ("run", "hello", None),
        ("dir.rs/README", "", None),
        ("a.md", "", None),
    ] {
        assert_eq!(Lang::of(path, line.as_bytes()), want, "{path} {line}");
    }
}

#[test]
fn headers_are_c_or_cpp_by_content() {
    let mut p = Parser::new();
    let c = p.defs(Lang::Header, b"static inline int f(int class) { return class; }\n");
    assert_eq!((c.len(), p.status()), (1, Status::Complete));
    let cpp = p.defs(Lang::Header, b"class A {\n  void g() {}\n};\n");
    assert_eq!(cpp.iter().map(|d| d.kind).collect::<Vec<_>>(), [Kind::Class, Kind::Method]);
}

/// Prototypes and forward declarations are not definitions; kernel-style and
/// export macros must not hide the real ones.
#[test]
fn c_macros_and_prototypes() {
    let mut p = Parser::new();
    let src = "int proto(int a);\nextern int other(void);\nstruct fwd;\nenum e x;\n\
               SYSCALL_DEFINE3(read, unsigned int, fd, char __user *, buf, size_t, n)\n{\n\treturn 0;\n}\n\
               static int __init foo_init(void)\n{\n\treturn 0;\n}\n\
               int __must_check chk(void) { return 1; }\n\
               #define LIST(name) \\\n\tstruct list name\n\
               int (*get(void))(int) { return 0; }\n";
    let defs = p.defs(Lang::C, src.as_bytes());
    let got: Vec<_> = defs.iter().map(|d| (d.name.as_str(), d.start_line, d.end_line)).collect();
    assert_eq!(
        got,
        [("read", 5, 8), ("foo_init", 9, 12), ("chk", 13, 13), ("LIST", 14, 15), ("get", 16, 16)]
    );
    let cpp = p.defs(Lang::Cpp, b"class API_EXPORT Foo {\n  Foo() {}\n};\n");
    assert_eq!(cpp.iter().map(|d| d.name.as_str()).collect::<Vec<_>>(), ["Foo", "Foo"]);
}

/// A name starting with a digit is what is left of a parse that went wrong.
#[test]
fn no_name_starts_with_a_digit() {
    let src = "SYSCALL_DEFINE6(32_mmap2, unsigned long, addr)\n{\n\treturn 0;\n}\nint ok(void) { return 1; }\n";
    let defs = Parser::new().defs(Lang::C, src.as_bytes());
    assert!(defs.iter().any(|d| d.name == "ok"), "{defs:?}");
    assert!(!defs.iter().any(|d| d.name.starts_with(|c: char| c.is_ascii_digit())), "{defs:?}");
}

#[test]
fn size_cap() {
    let mut p = Parser::with_limits(Limits { max_bytes: 16, ..Limits::default() });
    assert!(p.defs(Lang::Rust, b"fn a_long_name_here() {}").is_empty());
    assert_eq!(p.status(), Status::TooLarge);
    assert_eq!(p.defs(Lang::Rust, b"fn a() {}").len(), 1);
    assert_eq!(p.status(), Status::Complete);
}

/// The cap that counts is on work: a file that takes long, as this one does without optimizing, gives all it
/// has, and one that is cut short is cut at the same place whatever the machine is doing.
#[test]
fn work_cap_not_clock() {
    let big = "fn f() { let x = 1; }\n".repeat(40_000);
    let mut p = Parser::new();
    assert_eq!(p.defs(Lang::Rust, big.as_bytes()).len(), 40_000);
    assert_eq!(p.status(), Status::Complete);
    p.limits = Limits { steps: 10, steps_per_kib: 0, ..Limits::default() };
    assert!(p.defs(Lang::Rust, big.as_bytes()).is_empty());
    assert_eq!(p.status(), Status::Exhausted);
    // The interrupted parse must not leak into the next one.
    p.limits = Limits::default();
    let defs = p.defs(Lang::Rust, b"fn after() {}");
    assert_eq!(defs.iter().map(|d| d.name.as_str()).collect::<Vec<_>>(), ["after"]);
    assert_eq!(p.status(), Status::Complete);
}

/// Past its time a file gives nothing, however little work was counted, and the next one is whole.
#[test]
fn time_cap() {
    let big = "fn f() { let x = 1; }\n".repeat(40_000);
    let no_time = Limits { time: Duration::ZERO, time_per_kib: Duration::ZERO, ..Limits::default() };
    let mut p = Parser::with_limits(no_time);
    assert!(p.defs(Lang::Rust, big.as_bytes()).is_empty());
    assert_eq!(p.status(), Status::Exhausted);
    p.limits = Limits::default();
    assert_eq!(p.defs(Lang::Rust, b"fn after() {}").len(), 1);
    assert_eq!(p.status(), Status::Complete);
}

#[test]
fn syntax_errors_keep_what_they_can() {
    let mut p = Parser::new();
    let defs = p.defs(Lang::Rust, b"fn good() {}\n\n@@@ ((( \n\nfn also() {}\n");
    assert_eq!(p.status(), Status::SyntaxErrors);
    assert!(defs.iter().any(|d| d.name == "good"), "{defs:?}");
}

/// Deterministic noise: random bytes and random code-like tokens.
#[test]
fn garbage_never_panics_or_hangs() {
    const WORDS: &[&str] = &[
        "fn ", "class ", "def ", "struct ", "{", "}", "(", ")", ";", "\n", "\"", "'", "/*", "*/",
        "//", "#", "<", ">", "::", "=", " x ", "if ", "end", "`", "${", "#define ", "\\", "@",
        "[", "]", "<?php ", "func ", "__init ", "é", "\0",
    ];
    let mut seed = 0x9E3779B97F4A7C15_u64;
    let mut rand = move |n: usize| {
        seed ^= seed << 13;
        seed ^= seed >> 7;
        seed ^= seed << 17;
        (seed % n as u64) as usize
    };
    let mut p = Parser::new();
    for round in 0..600 {
        let len = rand(3000);
        let mut src = Vec::new();
        while src.len() < len {
            if round % 3 == 0 {
                src.push(rand(256) as u8);
            } else {
                src.extend_from_slice(WORDS[rand(WORDS.len())].as_bytes());
            }
        }
        let lang = Lang::ALL[round % Lang::ALL.len()];
        let before = worked();
        let defs = p.defs(lang, &src);
        let lines = src.split(|&b| b == b'\n').count() as u32;
        for (i, d) in defs.iter().enumerate() {
            assert!(1 <= d.start_line && d.start_line <= d.name_line, "{lang:?} {d:?}");
            assert!(d.name_line <= d.end_line && d.end_line <= lines, "{lang:?} {d:?}");
            assert!(d.parent.is_none_or(|x| (x as usize) < i), "{lang:?} {d:?}");
        }
        let took = worked() - before;
        assert!(took < Duration::from_secs(2), "{lang:?} {took:?}");
    }
}

/// Deep nesting and huge flat files stay within the cap.
#[test]
fn hostile_shapes() {
    let mut p = Parser::new();
    for src in [
        "(".repeat(200_000),
        "{".repeat(200_000),
        "// c\n".repeat(100_000) + "fn f() {}",
        "#define A 1\n".repeat(60_000),
        "(".repeat(1_000_000),
        format!("x = [{}]", "0,".repeat(500_000)),
    ] {
        for lang in [Lang::Rust, Lang::C, Lang::Go, Lang::JavaScript, Lang::Ruby] {
            let before = worked();
            p.defs(lang, src.as_bytes());
            let took = worked() - before;
            // The parse, and as much again to walk the tree and free it.
            let most = p.limits.time_of(src.len()) * 2;
            assert!(took < most, "{lang:?} {took:?}, {most:?} at most");
        }
    }
}
