package store

// Numbers of the operating system that the standard syscall package lacks.
// They hold for Linux on amd64, so the package builds only there.
const (
	// sysRenameat2 is the number of the system call renameat2.
	sysRenameat2 = 316

	// flagOPath is the flag O_PATH of open. It opens an entry as a handle,
	// with no access to its content.
	flagOPath = 0x200000

	// flagRenameNoReplace is the flag RENAME_NOREPLACE of renameat2. The
	// call then fails with EEXIST when the new name exists.
	flagRenameNoReplace = 1

	// sysFchmodat2 is the number of the system call fchmodat2. With the
	// empty name and flagAtEmptyPath it sets the mode of a handle itself.
	sysFchmodat2 = 452

	// flagAtEmptyPath is the flag AT_EMPTY_PATH of the calls that end in "at".
	flagAtEmptyPath = 0x1000

	// atFdcwd is AT_FDCWD: in place of an open directory, it makes a call
	// that ends in "at" start a path at the working directory.
	atFdcwd = -0x64
)
