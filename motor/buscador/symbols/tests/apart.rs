//! The definitions from a process of its own. This same program is that process: hence no harness.

use std::io::{Read, Write};
use std::path::Path;
use std::sync::atomic::{AtomicBool, Ordering};
use std::time::{Duration, Instant};

use find_symbols::{Extractor, Lang, Parser, Program, Status, serve};

static NO: AtomicBool = AtomicBool::new(false);

/// This program again, as `args` say.
fn this(args: &[&str]) -> Option<Program> {
    let path = std::env::current_exe().unwrap();
    Some(Program { path, args: args.iter().map(Into::into).collect() })
}

/// Says hello and ends when it is given a file, while `lock` exists; then it is a good one.
fn ends_with_a_file(lock: &str) {
    if !Path::new(lock).exists() {
        return serve().unwrap();
    }
    let mut out = std::io::stdout();
    out.write_all(b"defs").unwrap();
    out.flush().unwrap();
    std::io::stdin().read_exact(&mut [0; 5]).unwrap();
}

/// Answers any file with a definition that is not in it.
fn lies() {
    let mut out = std::io::stdout();
    out.write_all(b"defs").unwrap();
    out.flush().unwrap();
    std::io::stdin().read_exact(&mut [0; 5]).unwrap();
    let mut answer = vec![0, 1, 0, 0, 0, 0];
    for n in [0u32, 1 << 30, 1, 1, 1, 0] {
        answer.extend(n.to_le_bytes());
    }
    out.write_all(&answer).unwrap();
    out.flush().unwrap();
    let _ = std::io::stdin().read_to_end(&mut Vec::new());
}

/// Gets a file, and the signal to end.
fn told() {
    let mut out = std::io::stdout();
    out.write_all(b"defs").unwrap();
    out.flush().unwrap();
    std::io::stdin().read_exact(&mut [0; 5]).unwrap();
    // SAFETY: a signal to this process, which does not handle it.
    unsafe { libc::raise(libc::SIGTERM) };
}

/// Takes 512 MiB for a file, a little at a time, and then answers that it has no definitions.
fn grows() {
    let mut out = std::io::stdout();
    out.write_all(b"defs").unwrap();
    out.flush().unwrap();
    std::io::stdin().read_exact(&mut [0; 5]).unwrap();
    let mut taken = Vec::new();
    for i in 0..128u8 {
        taken.push(std::hint::black_box(vec![i | 1; 4 << 20]));
        std::thread::sleep(Duration::from_millis(5));
    }
    std::thread::sleep(Duration::from_millis(200));
    out.write_all(&[0; 5]).unwrap();
    out.flush().unwrap();
    let _ = std::io::stdin().read_to_end(&mut Vec::new());
}

/// Never answers.
fn waits() {
    let mut out = std::io::stdout();
    out.write_all(b"defs").unwrap();
    out.flush().unwrap();
    let _ = std::io::stdin().read_to_end(&mut Vec::new());
}

const FILES: [(Lang, &str); 5] = [
    (Lang::Rust, "/// Doc.\nstruct A;\n\nimpl A {\n    fn b(&self) {}\n}\n"),
    (Lang::Header, "class A {\n  void g() {}\n};\n"),
    (Lang::Python, "class Ñu:\n    def f(self):\n        pass\n"),
    (Lang::Templ, "package a\n\ntempl Hola() {\n\t<p>hola</p>\n}\n"),
    (Lang::Rust, "fn good() {}\n\n@@@ ((( \n"),
];

fn same_as_in_this_one() {
    let (mut here, mut apart) = (Parser::new(), Extractor::with(this(&["serve"])));
    for (lang, src) in FILES {
        let want = here.defs(lang, src.as_bytes());
        assert!(!want.is_empty(), "{lang:?}");
        assert_eq!(apart.defs(lang, src.as_bytes(), &NO).unwrap(), want, "{lang:?}");
        assert_eq!(apart.status(), here.status(), "{lang:?}");
    }
    assert!(apart.defs(Lang::Rust, &vec![b' '; (1 << 20) + 1], &NO).unwrap().is_empty());
    assert_eq!(apart.status(), Status::TooLarge);
}

fn one_that_ends_only_costs_its_file() {
    let lock = std::env::temp_dir().join(format!("find-symbols-{}", std::process::id()));
    std::fs::write(&lock, "").unwrap();
    let mut apart = Extractor::with(this(&["ends", lock.to_str().unwrap()]));
    for lang in Lang::ALL {
        assert!(apart.defs(lang, b"fn a() {}", &NO).unwrap().is_empty(), "{lang:?}");
        assert_eq!(apart.status(), Status::Exhausted, "{lang:?}");
    }
    std::fs::remove_file(&lock).unwrap();
    assert_eq!(apart.defs(Lang::Rust, b"fn a() {}", &NO).unwrap().len(), 1);
    assert_eq!(apart.status(), Status::Complete);
}

fn what_it_says_is_checked() {
    let mut apart = Extractor::with(this(&["lies"]));
    assert!(apart.defs(Lang::Rust, b"fn a() {}", &NO).unwrap().is_empty());
    assert_eq!(apart.status(), Status::Exhausted);
}

fn it_is_not_waited_for_when_told_to_stop() {
    let stop = AtomicBool::new(false);
    std::thread::scope(|s| {
        s.spawn(|| {
            std::thread::sleep(Duration::from_millis(100));
            stop.store(true, Ordering::Relaxed);
        });
        let start = Instant::now();
        let e = Extractor::with(this(&["waits"])).defs(Lang::Rust, b"fn a() {}", &stop).unwrap_err();
        assert_eq!(e.kind(), std::io::ErrorKind::Interrupted);
        assert!(start.elapsed() < Duration::from_secs(10));
    });
}

/// As when the service it belongs to is stopped.
fn one_told_to_end_says_nothing_of_the_file() {
    let e = Extractor::with(this(&["told"])).defs(Lang::Rust, b"fn a() {}", &NO).unwrap_err();
    assert_eq!(e.kind(), std::io::ErrorKind::Interrupted);
}

/// Elsewhere it is the system that holds `serve` to its room.
#[cfg(target_os = "macos")]
fn one_that_takes_too_much_memory_is_ended() {
    let mut apart = Extractor::with(this(&["grows"]));
    assert!(apart.defs(Lang::Rust, b"fn a() {}", &NO).unwrap().is_empty());
    assert_eq!(apart.status(), Status::Exhausted);
}

/// It is not a file without definitions: whoever asks has to know.
fn none_to_be_had_is_an_error() {
    let nowhere = Program { path: "/nowhere/to/be/found".into(), args: Vec::new() };
    for program in [Some(nowhere), this(&["silent"])] {
        assert!(Extractor::with(program).defs(Lang::Rust, b"fn a() {}", &NO).is_err());
    }
}

fn main() {
    let args: Vec<String> = std::env::args().skip(1).collect();
    match args.iter().map(String::as_str).collect::<Vec<_>>()[..] {
        ["serve"] => serve().unwrap(),
        ["ends", lock] => ends_with_a_file(lock),
        ["lies"] => lies(),
        ["grows"] => grows(),
        ["waits"] => waits(),
        ["told"] => told(),
        ["silent"] => {}
        _ => {
            same_as_in_this_one();
            one_that_ends_only_costs_its_file();
            what_it_says_is_checked();
            it_is_not_waited_for_when_told_to_stop();
            one_told_to_end_says_nothing_of_the_file();
            #[cfg(target_os = "macos")]
            one_that_takes_too_much_memory_is_ended();
            none_to_be_had_is_an_error();
            println!("test apart ... ok");
        }
    }
}
