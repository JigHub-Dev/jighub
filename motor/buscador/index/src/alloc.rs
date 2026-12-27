//! Keeping the process's memory close to what it is using.

/// Gives the memory the allocator holds free back to the system: for the end of a big job. Only glibc keeps
/// enough of it to matter.
pub fn return_freed_memory() {
    #[cfg(all(target_os = "linux", target_env = "gnu"))]
    // SAFETY: only releases free memory of the allocator.
    unsafe {
        libc::malloc_trim(0);
    }
}
