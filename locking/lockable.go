package locking

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/git-lfs/git-lfs/v3/errors"
	"github.com/git-lfs/git-lfs/v3/filepathfilter"
	"github.com/git-lfs/git-lfs/v3/git"
	"github.com/git-lfs/git-lfs/v3/git/gitattr"
	"github.com/git-lfs/git-lfs/v3/subprocess"
	"github.com/git-lfs/git-lfs/v3/tools"
	"github.com/git-lfs/git-lfs/v3/tr"
	"github.com/rubyist/tracerx"
)

// GetLockablePatterns returns a list of patterns in .gitattributes which are
// marked as lockable
func (c *Client) GetLockablePatterns() []string {
	c.ensureLockablesLoaded()
	return c.lockablePatterns
}

func (c *Client) ensureLockablesLoaded() {
	c.lockableMutex.Lock()
	defer c.lockableMutex.Unlock()

	// Only load once
	if c.lockablePatterns == nil {
		c.refreshLockablePatterns()
	}
}

// Internal function to repopulate lockable patterns
// You must have locked the c.lockableMutex in the caller
func (c *Client) refreshLockablePatterns() {
	paths := gitattr.GetAttributePaths(gitattr.NewMacroProcessor(), c.LocalWorkingDir, c.LocalGitDir)
	// Always make non-nil even if empty
	c.lockablePatterns = make([]string, 0, len(paths))
	for _, p := range paths {
		if p.Lockable {
			c.lockablePatterns = append(c.lockablePatterns, filepath.ToSlash(p.Path))
		}
	}
}

// IsFileLockable returns whether a specific file path is marked as Lockable,
// ie has the 'lockable' attribute in .gitattributes
// path should be relative to repository root
func (c *Client) IsFileLockable(path string) bool {
	files, err := c.lockableFiles([]string{path})
	if err != nil {
		tracerx.Printf("Error checking lockable attribute: %v", err)
	}
	return len(files) > 0
}

func (c *Client) lockableFiles(files []string) ([]string, error) {
	if len(files) == 0 {
		return nil, nil
	}

	cmd, err := subprocess.ExecCommand("git", "check-attr", "-z", "--stdin", gitattr.LockableAttrib)
	if err != nil {
		return nil, err
	}
	cmd.Dir = c.LocalWorkingDir

	var input strings.Builder
	for _, file := range files {
		input.WriteString(filepath.ToSlash(file))
		input.WriteByte(0)
	}
	cmd.Stdin = strings.NewReader(input.String())

	output, err := cmd.Output()
	if err != nil {
		return nil, err
	}

	var lockable []string
	fields := strings.Split(string(output), "\x00")
	for i := 0; i+2 < len(fields); i += 3 {
		switch fields[i+2] {
		case "set", "true":
			lockable = append(lockable, fields[i])
		}
	}
	return lockable, nil
}

// FixAllLockableFileWriteFlags recursively scans the repo looking for files which
// are lockable, and makes sure their write flags are set correctly based on
// whether they are currently locked or unlocked.
// Files which are unlocked are made read-only, files which are locked are made
// writeable.
// This function can be used after a clone or checkout to ensure that file
// state correctly reflects the locking state
func (c *Client) FixAllLockableFileWriteFlags() error {
	lsFiles, err := git.NewLsFiles(c.LocalWorkingDir, !c.ModifyIgnoredFiles, false)
	if err != nil {
		return err
	}

	files := make([]string, 0, len(lsFiles.Files))
	for file := range lsFiles.Files {
		files = append(files, file)
	}
	return c.FixLockableFileWriteFlags(files)
}

// FixFileWriteFlagsInDir scans dir (which can either be a relative dir
// from the root of the repo, or an absolute dir within the repo) looking for
// files to change permissions for.
// If lockablePatterns is non-nil, then any file matching those patterns will be
// checked to see if it is currently locked by the current committer, and if so
// it will be writeable, and if not locked it will be read-only.
// If unlockablePatterns is non-nil, then any file matching those patterns will
// be made writeable if it is not already. This can be used to reset files to
// writeable when their 'lockable' attribute is turned off.
func (c *Client) FixFileWriteFlagsInDir(dir string, lockablePatterns, unlockablePatterns []string) error {

	// early-out if no patterns
	if len(lockablePatterns) == 0 && len(unlockablePatterns) == 0 {
		return nil
	}

	absPath := dir
	if !filepath.IsAbs(dir) {
		absPath = filepath.Join(c.LocalWorkingDir, dir)
	}
	stat, err := os.Stat(absPath)
	if err != nil {
		return err
	}
	if !stat.IsDir() {
		return errors.New(tr.Tr.Get("%q is not a valid directory", dir))
	}

	var lockableFilter *filepathfilter.Filter
	var unlockableFilter *filepathfilter.Filter
	if lockablePatterns != nil {
		lockableFilter = filepathfilter.New(lockablePatterns, nil, filepathfilter.GitAttributes, c.cfg.Git)
	}
	if unlockablePatterns != nil {
		unlockableFilter = filepathfilter.New(unlockablePatterns, nil, filepathfilter.GitAttributes, c.cfg.Git)
	}

	return c.fixFileWriteFlags(absPath, c.LocalWorkingDir, lockableFilter, unlockableFilter)
}

// Internal implementation of fixing file write flags with precompiled filters
func (c *Client) fixFileWriteFlags(absPath, workingDir string, lockable, unlockable *filepathfilter.Filter) error {

	// Build a list of files
	lsFiles, err := git.NewLsFiles(workingDir, !c.ModifyIgnoredFiles, false)
	if err != nil {
		return err
	}

	for f := range lsFiles.Files {
		f = filepath.ToSlash(f)
		err = c.fixSingleFileWriteFlags(f, lockable != nil && lockable.Allows(f), unlockable != nil && unlockable.Allows(f))
		if err != nil {
			return err
		}
	}

	return nil
}

// FixLockableFileWriteFlags checks each file in the provided list, and for
// those which are lockable, makes sure their write flags are set correctly
// based on whether they are currently locked or unlocked. Files which are
// unlocked are made read-only, files which are locked are made writeable.
// Files which are not lockable are ignored.
// This function can be used after a clone or checkout to ensure that file
// state correctly reflects the locking state, and is more efficient than
// FixAllLockableFileWriteFlags when you know which files changed
func (c *Client) FixLockableFileWriteFlags(files []string) error {
	// early-out if no lockable patterns
	if len(c.GetLockablePatterns()) == 0 {
		return nil
	}

	lockable, err := c.lockableFiles(files)
	if err != nil {
		return err
	}

	var multiErr error
	for _, f := range lockable {
		err := c.fixSingleFileWriteFlags(f, true, false)
		if err != nil {
			multiErr = errors.Join(multiErr, err)
		}
	}

	return multiErr
}

// fixSingleFileWriteFlags fixes write flags on a single file
func (c *Client) fixSingleFileWriteFlags(file string, lockable, unlockable bool) error {
	if !lockable && !unlockable {
		return nil
	}
	err := tools.SetFileWriteFlag(file, !lockable || c.IsFileLockedByCurrentCommitter(file))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}
