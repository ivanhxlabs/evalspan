# EvalSpan's folder is reached only through a checked directory descriptor

EvalSpan's folder holds adapter registrations, so anyone who can change it can change the program EvalSpan runs. Registrations live outside every project, so project files can select an adapter but never register one. `internal/home` checks the folder once and then works only relative to the opened directory, never through a path that could be replaced after the check.

- Check ownership and permissions before probing for Git metadata, so missing search permission can't hide an unsafe folder behind a probe error. After a permission error, a non-following stat may only add a refusal, never grant access.
- Check repository ancestry for both the given location and where it resolves, since a project could control a link to an otherwise acceptable folder. A `.git` file counts as well as a directory (worktrees, submodules). A regular file that appears only on the lexically cleaned path can't contain a repository, so checking goes on.
- Resolve symlinks one component at a time, even when the destination doesn't exist yet. Resolve each link before the `..` that follows it, and refuse to traverse a missing directory instead of cleaning it away. Open the result with `O_NOFOLLOW` and recheck a previously absent folder after `describe`.
- Pin directories with `O_PATH` on Linux and `O_SEARCH` on Darwin, so known child names work without permission to list.
- Never chmod by name. Create directories with owner access under a brief private umask; the process-wide umask changes only during synchronous creation. Restore modes with `Fchmodat` relative to the checked descriptor, because Linux `O_PATH` descriptors don't support `fchmod`. The `forbidigo` lint bans `os.Chmod`, `unix.Chmod` and `syscall.Chmod` outside tests.
- Open stored files with `O_NONBLOCK` so a planted FIFO can't stall EvalSpan, require exactly one hard link before modifying one, and set 0600 explicitly on the opened file.
- Replace files by writing and syncing a private temporary file in the same directory, then renaming it over the original.
- Lock with `flock` so a crashed owner leaves no stale lock. Lock a descriptor opened as `.` relative to the checked one: Linux can't lock `O_PATH` descriptors, and reopening the path could pick a replacement. Restore owner read access before locking the registry folder, because a valid folder may allow writing and searching but not reading.
- Open the registry without following links or blocking on FIFOs, and validate the opened descriptor.
- Refuse adapter operations when another account can modify the folder or the registry.
- Reject suite aliases that differ only by case: batch copies use aliases as file names, and the folder may be on a case-insensitive filesystem.
- Write a trial's captured events after the adapter exits, so a storage failure is EvalSpan's and not the adapter's. Afterwards, revalidate the harness-output file and restore its permissions, since the adapter may have replaced it.
