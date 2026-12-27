//! Work done by several threads in chunks, consumed in order, with a bounded number of chunks in
//! flight. Chunks start at one item, so a query that wants few results starts answering at once.

use std::collections::BTreeMap;
use std::ops::ControlFlow;
use std::panic::{AssertUnwindSafe, catch_unwind};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{Condvar, Mutex};
use std::time::Duration;

use anyhow::{Result, anyhow};

const MAX_CHUNK: usize = 32;

/// What the items in flight may weigh together: `of` while one is being worked on, `held` by its
/// result until it is consumed. A chunk heavier than the cap goes alone.
pub(crate) struct Weights<'a, T> {
    pub cap: u64,
    pub of: &'a (dyn Fn(usize) -> u64 + Sync),
    pub held: &'a (dyn Fn(&T) -> u64 + Sync),
}

/// Calls `work(state, i)` for `0..n` on `threads` threads and `sink(i, result)` in order, until
/// `sink` breaks. While it waits, this thread calls `tick` every few milliseconds.
pub(crate) fn ordered<S, T: Send>(
    threads: usize,
    n: usize,
    weights: Weights<'_, T>,
    state: impl Fn() -> S + Sync,
    work: impl Fn(&mut S, usize) -> Result<T> + Sync,
    tick: &mut dyn FnMut(),
    mut sink: impl FnMut(usize, T) -> Result<ControlFlow<()>>,
) -> Result<()> {
    let threads = threads.clamp(1, n.max(1));
    struct Shared<T> {
        next: usize,
        /// Chunks handed out and not yet consumed, and their weight.
        flying: usize,
        weight: u64,
        done: BTreeMap<usize, (u64, Result<Vec<T>>)>,
        /// Threads asleep for lack of room.
        waiting: usize,
        stop: bool,
    }
    let window = threads * 16;
    let shared: Mutex<Shared<T>> = Mutex::new(Shared {
        next: 0,
        flying: 0,
        weight: 0,
        done: BTreeMap::new(),
        waiting: 0,
        stop: false,
    });
    let (space, ready) = (Condvar::new(), Condvar::new());
    // Nothing more will be consumed: a thread drops the rest of its chunk.
    let over = AtomicBool::new(false);
    std::thread::scope(|scope| {
        for _ in 0..threads {
            scope.spawn(|| {
                let mut local = state();
                loop {
                    let (from, to, weight) = {
                        let mut s = shared.lock().unwrap();
                        // Chunks are handed out in order, so the one the consumer waits for
                        // is always among those in flight.
                        loop {
                            if s.stop || s.next >= n {
                                return;
                            }
                            let from = s.next;
                            let size = (from / (threads * 4)).clamp(1, MAX_CHUNK);
                            let (mut to, mut weight) = (from + 1, (weights.of)(from));
                            let share = weights.cap / (threads as u64 * 2);
                            while to < n.min(from + size) {
                                let more = weight.saturating_add((weights.of)(to));
                                if more > share {
                                    break;
                                }
                                (to, weight) = (to + 1, more);
                            }
                            let fits = s.weight.saturating_add(weight) <= weights.cap;
                            if s.flying < window && (fits || s.flying == 0) {
                                (s.next, s.flying, s.weight) = (to, s.flying + 1, s.weight + weight);
                                // Woken one at a time: whoever gets work passes it on.
                                if s.waiting > 0 && s.flying < window {
                                    space.notify_one();
                                }
                                break (from, to, weight);
                            }
                            s.waiting += 1;
                            s = space.wait(s).unwrap();
                            s.waiting -= 1;
                        }
                    };
                    let result = catch_unwind(AssertUnwindSafe(|| {
                        let wanted = |_: &usize| !over.load(Ordering::Relaxed);
                        (from..to).take_while(wanted).map(|i| work(&mut local, i)).collect()
                    }))
                    .unwrap_or_else(|_| Err(anyhow!("a search thread panicked")));
                    let held = result
                        .as_ref()
                        .map_or(0, |r: &Vec<T>| r.iter().map(weights.held).sum());
                    let mut s = shared.lock().unwrap();
                    s.weight = s.weight - weight + held;
                    s.done.insert(from, (held, result));
                    let wake = s.waiting > 0;
                    drop(s);
                    ready.notify_one();
                    if wake {
                        space.notify_one();
                    }
                }
            });
        }
        let mut consume = || -> Result<()> {
            let mut i = 0;
            while i < n {
                let (weight, chunk) = {
                    let mut s = shared.lock().unwrap();
                    loop {
                        tick();
                        if let Some(r) = s.done.remove(&i) {
                            break r;
                        }
                        s = ready.wait_timeout(s, Duration::from_millis(10)).unwrap().0;
                    }
                };
                for result in chunk? {
                    if sink(i, result)?.is_break() {
                        return Ok(());
                    }
                    i += 1;
                }
                // Only now is what the chunk held gone.
                let mut s = shared.lock().unwrap();
                (s.flying, s.weight) = (s.flying - 1, s.weight - weight);
                let wake = s.waiting > 0;
                drop(s);
                if wake {
                    space.notify_one();
                }
            }
            Ok(())
        };
        let result = consume();
        over.store(true, Ordering::Relaxed);
        shared.lock().unwrap().stop = true;
        space.notify_all();
        result
    })
}
