//go:build linux
// +build linux

package tools

import (
	"io"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// CheckCloneFileSupported runs explicit test of clone file on supplied directory.
// This function creates some (src and dst) file in the directory and remove after test finished.
//
// If check failed (e.g. directory is read-only), returns err.
func CheckCloneFileSupported(dir string) (supported bool, err error) {
	src, err := os.CreateTemp(dir, "src")
	if err != nil {
		return false, err
	}
	defer func() {
		src.Close()
		os.Remove(src.Name())
	}()

	dst, err := os.CreateTemp(dir, "dst")
	if err != nil {
		return false, err
	}
	defer func() {
		dst.Close()
		os.Remove(dst.Name())
	}()

	if ok, err := CloneFile(dst, src); err != nil {
		return false, err
	} else {
		return ok, nil
	}
}

func CloneFile(writer io.Writer, reader io.Reader) (bool, error) {
	fdst, fdstFound := writer.(*os.File)
	fsrc, fsrcFound := reader.(*os.File)
	if fdstFound && fsrcFound {
		if err := unix.IoctlFileClone(int(fdst.Fd()), int(fsrc.Fd())); err != nil {
			return false, err
		}
		return true, nil
	}
	return false, nil
}

func CloneFileByPath(dst, src string) (bool, error) {
	srcFile, err := os.Open(src)
	if err != nil {
		return false, err
	}
	defer srcFile.Close()

	// Clone into a temporary file in the destination directory and rename
	// it over dst only after the clone succeeds, so that an existing file
	// at dst is never truncated or removed when cloning fails.
	tmpFile, err := os.CreateTemp(filepath.Dir(dst), ".git-lfs-clone-*")
	if err != nil {
		return false, err
	}
	tmpName := tmpFile.Name()
	defer os.Remove(tmpName)

	ok, err := CloneFile(tmpFile, srcFile)
	if closeErr := tmpFile.Close(); err == nil && closeErr != nil {
		err = closeErr
	}
	if err != nil || !ok {
		return false, err
	}

	// Preserve the permissions of an existing destination file, since
	// the temporary file is created with mode 0600.
	if fi, statErr := os.Stat(dst); statErr == nil {
		if err := os.Chmod(tmpName, fi.Mode().Perm()); err != nil {
			return false, err
		}
	}

	if err := os.Rename(tmpName, dst); err != nil {
		return false, err
	}

	return true, nil
}
