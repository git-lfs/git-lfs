//go:build !windows
// +build !windows

package tools

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCloneFileByPathPreservesDestinationOnFailure(t *testing.T) {
	if supported, err := CheckCloneFileSupported(t.TempDir()); err != nil || !supported {
		t.Skipf("clone file not supported: %v", err)
	}

	dir := t.TempDir()
	dst := filepath.Join(dir, "dst")
	require.NoError(t, os.WriteFile(dst, []byte("keep"), 0644))

	srcDir := filepath.Join(dir, "src-dir")
	require.NoError(t, os.Mkdir(srcDir, 0755))

	// Cloning a directory fails after the destination has been prepared
	// (or cannot replace the existing file), which used to truncate or
	// remove the existing destination file.
	ok, err := CloneFileByPath(dst, srcDir)
	assert.Error(t, err)
	assert.False(t, ok)

	contents, err := os.ReadFile(dst)
	require.NoError(t, err)
	assert.Equal(t, "keep", string(contents))
}

func TestCloneFileByPathPreservesDestinationWhenCloneFails(t *testing.T) {
	if supported, err := CheckCloneFileSupported(t.TempDir()); err != nil || !supported {
		t.Skipf("clone file not supported: %v", err)
	}

	dir := t.TempDir()
	dst := filepath.Join(dir, "dst")
	require.NoError(t, os.WriteFile(dst, []byte("keep"), 0644))

	ok, err := CloneFileByPath(dst, filepath.Join(dir, "missing"))
	assert.Error(t, err)
	assert.False(t, ok)

	contents, err := os.ReadFile(dst)
	require.NoError(t, err)
	assert.Equal(t, "keep", string(contents))
}

func TestCloneFileByPathPreservesDestinationPermissions(t *testing.T) {
	if supported, err := CheckCloneFileSupported(t.TempDir()); err != nil || !supported {
		t.Skipf("clone file not supported: %v", err)
	}

	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	require.NoError(t, os.WriteFile(src, []byte("new"), 0644))

	dst := filepath.Join(dir, "dst")
	require.NoError(t, os.WriteFile(dst, []byte("old"), 0640))
	require.NoError(t, os.Chmod(dst, 0640))

	ok, err := CloneFileByPath(dst, src)
	require.NoError(t, err)
	require.True(t, ok)

	contents, err := os.ReadFile(dst)
	require.NoError(t, err)
	assert.Equal(t, "new", string(contents))

	fi, err := os.Stat(dst)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0640), fi.Mode().Perm())
}
