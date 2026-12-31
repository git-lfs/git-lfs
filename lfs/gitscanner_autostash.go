package lfs

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/git-lfs/git-lfs/v3/git"
	"github.com/rubyist/tracerx"
)

// autostashFiles lists the files, relative to a Git directory, in which Git
// records the commit holding the local changes it set aside for a rebase or
// merge started with "--autostash". Git only adds that commit to "refs/stash"
// once the operation finishes, and then only if applying it fails or the
// operation is abandoned with "--quit", so while the operation is in progress
// the file is the sole reference to the commit.
var autostashFiles = []string{
	filepath.Join("rebase-merge", "autostash"),
	filepath.Join("rebase-apply", "autostash"),
	"MERGE_AUTOSTASH",
}

// autostashCommits returns the commits named in the autostash files of the
// main checkout and of every linked worktree, whose Git directories all reside
// under the given Git storage directory. Files which are missing, empty, or
// name an object which no longer exists are ignored.
func autostashCommits(storageDir string) []string {
	gitDirs := []string{storageDir}
	if entries, err := os.ReadDir(filepath.Join(storageDir, "worktrees")); err == nil {
		for _, entry := range entries {
			if entry.IsDir() {
				gitDirs = append(gitDirs, filepath.Join(storageDir, "worktrees", entry.Name()))
			}
		}
	}

	seen := make(map[string]struct{}, len(gitDirs))
	commits := make([]string, 0, len(gitDirs))
	for _, gitDir := range gitDirs {
		for _, name := range autostashFiles {
			filename := filepath.Join(gitDir, name)
			data, err := os.ReadFile(filename)
			if err != nil {
				continue
			}
			sha := strings.TrimSpace(string(data))
			if len(sha) == 0 {
				continue
			}
			if _, ok := seen[sha]; ok {
				continue
			}
			if _, err := git.GetCommitSummary(sha); err != nil {
				tracerx.Printf("Ignoring autostash reference %q in %s: %v", sha, filename, err)
				continue
			}
			seen[sha] = struct{}{}
			commits = append(commits, sha)
		}
	}

	return commits
}

// scanAutostash scans the commits named in the autostash files under the
// given Git storage directory for LFS pointers, in the same way as
// scanStashed() scans the stashes listed in "refs/stash". Each autostash is a
// merge commit whose first parent is the commit the operation started from and
// whose other parent, if any, holds the staged changes, so it needs the same
// two log calls: one restricted to the first-parent diff, and one covering the
// remaining commits in the range, such as that of the staged changes.
func scanAutostash(cb GitScannerFoundPointer, storageDir string) error {
	commits := autostashCommits(storageDir)
	if len(commits) == 0 {
		return nil
	}

	ranges := make([]string, len(commits))
	for i, sha := range commits {
		ranges[i] = fmt.Sprintf("%s^..%s", sha, sha)
	}

	logArgsList := [][]string{{"-m", "--first-parent"}, {}}
	for _, logArgs := range logArgsList {
		// Add standard search args to find lfs references
		logArgs = append(logArgs, logLfsSearchArgs...)
		logArgs = append(logArgs, ranges...)

		cmd, err := git.Log(logArgs...)
		if err != nil {
			return err
		}

		parseScannerLogOutput(cb, LogDiffAdditions, cmd, nil)
	}

	return nil
}
