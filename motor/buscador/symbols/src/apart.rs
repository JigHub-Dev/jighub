//! The definitions, taken out in a process of its own.
//!
//! The grammars are C code that is given anybody's files. A file they cannot deal with takes with it the
//! process it is parsed in, or its time, or its memory: that must be none that does anything else. The
//! process gets no environment, writes nothing down and ends when nobody is there to ask.
//!
//! It says `HELLO`, and then answers each request in turn. Numbers are `u32`, little endian.
//! - Request: language (one byte), length and content.
//! - Answer: status (one byte), how many definitions and, for each, its kind (one byte) and `NUMBERS`.

use std::ffi::OsString;
use std::io::{self, ErrorKind, Read, Write};
use std::os::fd::AsRawFd;
use std::os::unix::process::ExitStatusExt;
use std::path::PathBuf;
use std::process::{Child, ChildStdin, ChildStdout, Command, Stdio};
use std::sync::OnceLock;
use std::sync::atomic::{AtomicBool, Ordering};

use crate::{Def, KINDS, Lang, Parser, Status, worked};

const HELLO: [u8; 4] = *b"defs";
const STATUSES: [Status; 4] =
    [Status::Complete, Status::SyntaxErrors, Status::TooLarge, Status::Exhausted];
/// Of a definition: where its name starts and ends, the lines of its name, its start and its end, and its parent (from 1).
const NUMBERS: usize = 6;
const DEF: usize = 1 + NUMBERS * 4;
/// Room for the process. No file of real code needs 192 MiB, and there may be several processes at once.
#[cfg(any(target_os = "linux", target_os = "macos"))]
const MEMORY: u64 = 256 << 20;

/// What to run to get a process that calls `serve`.
#[derive(Clone, Debug)]
pub struct Program {
    pub path: PathBuf,
    pub args: Vec<OsString>,
}

static PROGRAM: OnceLock<Program> = OnceLock::new();

/// From now on every new `Extractor` of this process uses `program`. For who starts, once.
pub fn run_apart(program: Program) {
    let _ = PROGRAM.set(program);
}

/// Definitions for one thread: from another process, or from this one if nobody said which to run.
pub struct Extractor {
    program: Option<Program>,
    here: Parser,
    running: Option<Running>,
    status: Status,
}

struct Running {
    child: Child,
    to: ChildStdin,
    from: ChildStdout,
    /// It has not been given any file.
    fresh: bool,
}

impl Drop for Running {
    fn drop(&mut self) {
        let _ = self.child.kill();
        let _ = self.child.wait();
    }
}

impl Default for Extractor {
    fn default() -> Self {
        Self::new()
    }
}

impl Extractor {
    pub fn new() -> Self {
        Self::with(PROGRAM.get().cloned())
    }

    pub fn with(program: Option<Program>) -> Self {
        Extractor { program, here: Parser::new(), running: None, status: Status::Complete }
    }

    /// How the last call went.
    pub fn status(&self) -> Status {
        self.status
    }

    /// As `Parser::defs`. A file that ends the process has no definitions; an error is that there is no process to be
    /// had or, if it is `Interrupted`, that `stop` was set, and the process is ended whatever it was doing, or that
    /// somebody told the process to end. That says nothing about the file.
    pub fn defs(&mut self, lang: Lang, content: &[u8], stop: &AtomicBool) -> io::Result<Vec<Def>> {
        let Some(program) = &self.program else {
            let defs = self.here.defs(lang, content);
            self.status = self.here.status();
            return Ok(defs);
        };
        if content.len() > self.here.limits.max_bytes {
            self.status = Status::TooLarge;
            return Ok(Vec::new());
        }
        loop {
            let mut running = match self.running.take() {
                Some(running) => running,
                None => Running::start(program)?,
            };
            let fresh = std::mem::take(&mut running.fresh);
            match running.ask(lang, content, stop) {
                Ok((defs, status)) => {
                    self.running = Some(running);
                    self.status = status;
                    return Ok(defs);
                }
                Err(e) if e.kind() == ErrorKind::Interrupted => return Err(e),
                Err(_) if running.told_to_end() => return Err(ErrorKind::Interrupted.into()),
                // One that had worked before may have ended because of what came before.
                Err(_) if !fresh => {}
                Err(_) => {
                    self.status = Status::Exhausted;
                    return Ok(Vec::new());
                }
            }
        }
    }
}

impl Running {
    fn start(program: &Program) -> io::Result<Running> {
        let mut child = Command::new(&program.path)
            .args(&program.args)
            .env_clear()
            .current_dir("/")
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .stderr(Stdio::null())
            .spawn()?;
        let (to, from) = (child.stdin.take(), child.stdout.take());
        let (Some(to), Some(from)) = (to, from) else { unreachable!("both were asked for") };
        let mut running = Running { child, to, from, fresh: true };
        let mut hello = [0; HELLO.len()];
        if running.from.read_exact(&mut hello).is_ok() && hello == HELLO {
            return Ok(running);
        }
        let _ = running.child.kill();
        let how = running.child.wait()?;
        Err(io::Error::other(format!("the process that takes them out was not ready: {how}")))
    }

    /// For one that did not answer: who stops a service tells all its processes.
    fn told_to_end(&mut self) -> bool {
        let _ = self.child.kill();
        self.child.wait().is_ok_and(|s| s.signal() == Some(libc::SIGTERM))
    }

    /// Until there is an answer to read. `Interrupted` if `stop` is set before.
    fn wait(&self, stop: &AtomicBool) -> io::Result<()> {
        let mut answer = libc::pollfd { fd: self.from.as_raw_fd(), events: libc::POLLIN, revents: 0 };
        while !stop.load(Ordering::Relaxed) {
            // SAFETY: `answer` is one valid `pollfd`, of a pipe that `self` keeps open.
            match unsafe { libc::poll(&mut answer, 1, 20) } {
                0 if self.outgrown() => return Err(ErrorKind::OutOfMemory.into()),
                0 => {}
                1.. => return Ok(()),
                _ => {
                    let e = io::Error::last_os_error();
                    if e.kind() != ErrorKind::Interrupted {
                        return Err(e);
                    }
                }
            }
        }
        Err(ErrorKind::Interrupted.into())
    }

    /// Whether it takes more than `MEMORY`. macOS holds no process to a limit: who waits for it has to look.
    #[cfg(target_os = "macos")]
    fn outgrown(&self) -> bool {
        // SAFETY: it is all numbers.
        let mut used: libc::rusage_info_v0 = unsafe { std::mem::zeroed() };
        let to = (&raw mut used).cast();
        // SAFETY: `to` has room for what `RUSAGE_INFO_V0` writes.
        let done = unsafe { libc::proc_pid_rusage(self.child.id() as libc::c_int, libc::RUSAGE_INFO_V0, to) };
        done == 0 && used.ri_phys_footprint > MEMORY
    }

    /// It has a limit of its own.
    #[cfg(not(target_os = "macos"))]
    fn outgrown(&self) -> bool {
        false
    }

    fn ask(&mut self, lang: Lang, content: &[u8], stop: &AtomicBool) -> io::Result<(Vec<Def>, Status)> {
        let mut head = [lang as u8, 0, 0, 0, 0];
        head[1..].copy_from_slice(&u32::try_from(content.len()).map_err(|_| damaged())?.to_le_bytes());
        self.to.write_all(&head)?;
        self.to.write_all(content)?;
        self.wait(stop)?;
        let mut head = [0; 5];
        self.from.read_exact(&mut head)?;
        let status = *STATUSES.get(usize::from(head[0])).ok_or_else(damaged)?;
        let count = number(&head[1..]) as usize;
        // One per name at most, and a name has bytes.
        if count > content.len() {
            return Err(damaged());
        }
        let mut data = vec![0; count * DEF];
        self.from.read_exact(&mut data)?;
        let lines = content.iter().filter(|&&b| b == b'\n').count() as u32 + 1;
        let defs = data.as_chunks::<DEF>().0.iter().enumerate().map(|(i, d)| read(i, d, content, lines));
        Ok((defs.collect::<Option<_>>().ok_or_else(damaged)?, status))
    }
}

fn damaged() -> io::Error {
    ErrorKind::InvalidData.into()
}

fn number(bytes: &[u8]) -> u32 {
    bytes.iter().rev().fold(0, |n, &b| n << 8 | u32::from(b))
}

/// Definition number `i`, if it can be one of `content`: what comes from the process is not to be trusted.
fn read(i: usize, data: &[u8], content: &[u8], lines: u32) -> Option<Def> {
    let (kind, rest) = data.split_first()?;
    let mut n = [0; NUMBERS];
    n.iter_mut().zip(rest.as_chunks::<4>().0).for_each(|(n, b)| *n = number(b));
    let [from, to, name_line, start_line, end_line, parent] = n;
    let name = content.get(from as usize..to as usize)?;
    let lines_in_order = 1 <= start_line && start_line <= end_line && end_line <= lines;
    if name.is_empty() || !lines_in_order || !(1..=lines).contains(&name_line) || parent as usize > i {
        return None;
    }
    Some(Def {
        name: String::from_utf8_lossy(name).into_owned(),
        kind: *KINDS.get(usize::from(*kind))?,
        name_bytes: from..to,
        name_line,
        start_line,
        end_line,
        parent: parent.checked_sub(1),
    })
}

/// Lowers one limit of this process, as far as it can be raised again.
macro_rules! limit {
    ($what:expr, $to:expr) => {{
        let mut now = libc::rlimit { rlim_cur: 0, rlim_max: 0 };
        // SAFETY: `now` is a valid `rlimit` to write to and to read from.
        let done = unsafe {
            libc::getrlimit($what, &mut now) == 0 && {
                now.rlim_cur = now.rlim_max.min($to);
                libc::setrlimit($what, &now) == 0
            }
        };
        if done { Ok(()) } else { Err(io::Error::last_os_error()) }
    }};
}

/// What the process does: answers until its input ends.
pub fn serve() -> io::Result<()> {
    // Nothing of the files is left behind, whatever way it ends.
    limit!(libc::RLIMIT_CORE, 0)?;
    // macOS has none of these. Its memory is looked at by who asks (`outgrown`).
    #[cfg(target_os = "linux")]
    {
        // It ends with who asks, also in the middle of a file. If that one is gone already, there is no input either.
        // SAFETY: it only takes the number of a signal.
        if unsafe { libc::prctl(libc::PR_SET_PDEATHSIG, libc::SIGKILL) } != 0 {
            return Err(io::Error::last_os_error());
        }
        limit!(libc::RLIMIT_AS, MEMORY)?;
        // Several at once may be more than there is: this is who the system is to end, not who asked.
        let _ = std::fs::write("/proc/self/oom_score_adj", "1000");
    }
    let (mut from, mut to) = (io::stdin().lock(), io::stdout().lock());
    to.write_all(&HELLO)?;
    to.flush()?;
    let mut parser = Parser::new();
    let (mut content, mut out) = (Vec::new(), Vec::new());
    loop {
        let mut head = [0; 5];
        match from.read_exact(&mut head) {
            Err(e) if e.kind() == ErrorKind::UnexpectedEof => return Ok(()),
            done => done?,
        }
        let lang = *Lang::ALL.get(usize::from(head[0])).ok_or_else(damaged)?;
        let len = number(&head[1..]) as usize;
        if len > parser.limits.max_bytes {
            return Err(damaged());
        }
        content.resize(len, 0);
        from.read_exact(&mut content)?;
        // The parser looks at its own limit between steps, and there are steps that last. Past this one the system
        // ends the process. It counts whole seconds.
        let most = worked() + parser.limits.time_of(len);
        limit!(libc::RLIMIT_CPU, most.as_secs() as libc::rlim_t + 2)?;
        let defs = parser.defs(lang, &content);
        out.clear();
        out.push(parser.status() as u8);
        out.extend((defs.len() as u32).to_le_bytes());
        for d in &defs {
            out.push(d.kind as u8);
            let parent = d.parent.map_or(0, |p| p + 1);
            for n in [d.name_bytes.start, d.name_bytes.end, d.name_line, d.start_line, d.end_line, parent] {
                out.extend(n.to_le_bytes());
            }
        }
        to.write_all(&out)?;
        to.flush()?;
    }
}
