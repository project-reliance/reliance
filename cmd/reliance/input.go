package main

import (
	"errors"
	"fmt"
	"syscall"
)

// errInputFile stands for an input file that cannot be used
// (docs/interface.md section 9.2). An error that wraps errOverLimit too is a
// file with more bytes than its limit, which a command can report in
// another way.
var (
	errInputFile = errors.New("input file cannot be used")
	errOverLimit = errors.New("the file has more bytes than its limit")
)

// readInput reads the file of an option by section 9.2. It opens the path as
// the operating system resolves it, so a symbolic link is followed. It does
// not wait on an entry that is not a regular file: the open does not wait,
// and such an entry is refused before anything is read from it. It reads at
// most limit bytes and one more, and it uses exactly the bytes it read.
//
// An error that wraps errInputFile is an input file that cannot be used.
// Every other error is a machine failure.
func readInput(path string, limit int) ([]byte, error) {
	var fd int
	err := retryInterrupted(func() error {
		var err error
		fd, err = syscall.Open(path, syscall.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOCTTY|syscall.O_CLOEXEC, 0)
		return err
	})
	switch {
	case errors.Is(err, syscall.ENOENT), errors.Is(err, syscall.ENOTDIR), errors.Is(err, syscall.ELOOP),
		errors.Is(err, syscall.ENAMETOOLONG), errors.Is(err, syscall.EACCES):
		return nil, fmt.Errorf("%w: open: %w", errInputFile, err)
	case errors.Is(err, syscall.ENXIO):
		// The open of a socket, or of a device without a driver, fails
		// with this error. Such an entry is not a regular file.
		return nil, fmt.Errorf("%w: the entry is not a regular file: %w", errInputFile, err)
	case err != nil:
		return nil, fmt.Errorf("open an input file: %w", err)
	}
	defer syscall.Close(fd)

	var st syscall.Stat_t
	if err := retryInterrupted(func() error { return syscall.Fstat(fd, &st) }); err != nil {
		return nil, fmt.Errorf("look at an input file: %w", err)
	}
	if st.Mode&syscall.S_IFMT != syscall.S_IFREG {
		return nil, fmt.Errorf("%w: the entry is not a regular file", errInputFile)
	}

	// The size that fstat gives is only a hint, because the file can grow
	// while it is read.
	data := make([]byte, 0, min(max(st.Size, 0), int64(limit))+1)
	for len(data) <= limit {
		if len(data) == cap(data) {
			data = append(data, 0)[:len(data)]
		}
		room := data[len(data):min(cap(data), limit+1)]
		var n int
		err := retryInterrupted(func() error {
			var err error
			n, err = syscall.Read(fd, room)
			return err
		})
		if err != nil {
			return nil, fmt.Errorf("read an input file: %w", err)
		}
		if n == 0 {
			return data, nil
		}
		data = data[:len(data)+n]
	}
	return nil, fmt.Errorf("%w: %w: more than %d bytes", errInputFile, errOverLimit, limit)
}

// retryInterrupted calls f again while a signal interrupts it.
func retryInterrupted(f func() error) error {
	for {
		if err := f(); !errors.Is(err, syscall.EINTR) {
			return err
		}
	}
}
