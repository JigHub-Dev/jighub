//! What a builder asks of the system: to run behind everyone else, and how much disk is left.

use std::ffi::CString;
use std::os::unix::ffi::OsStrExt;
use std::path::Path;

/// Nice 19 and idle IO for the calling thread alone; the threads it starts inherit both. Outside Linux it does
/// nothing, since there these calls act on the whole process.
pub fn lower_priority() {
    #[cfg(target_os = "linux")]
    // SAFETY: both calls take plain integers; 0 means the calling thread.
    unsafe {
        const IOPRIO_WHO_PROCESS: libc::c_int = 1;
        const IOPRIO_IDLE: libc::c_int = 3 << 13;
        libc::setpriority(libc::PRIO_PROCESS, 0, 19);
        libc::syscall(libc::SYS_ioprio_set, IOPRIO_WHO_PROCESS, 0, IOPRIO_IDLE);
    };
}

/// Bytes an unprivileged writer may still put on the filesystem of `path`, which has to exist.
pub fn free_bytes(path: &Path) -> Option<u64> {
    let path = CString::new(path.as_os_str().as_bytes()).ok()?;
    // SAFETY: `path` is a C string and `out` is only read after the call says it filled it.
    let out = unsafe {
        let mut out = std::mem::MaybeUninit::<libc::statvfs>::uninit();
        if libc::statvfs(path.as_ptr(), out.as_mut_ptr()) != 0 {
            return None;
        }
        out.assume_init()
    };
    // The widths of these fields differ between systems.
    #[allow(clippy::unnecessary_cast)]
    Some((out.f_bavail as u64).saturating_mul(out.f_frsize as u64))
}
