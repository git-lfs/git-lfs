package lfs

import (
	"bytes"
	"fmt"
	"io"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/git-lfs/git-lfs/v3/config"
	"github.com/git-lfs/git-lfs/v3/errors"
	"github.com/git-lfs/git-lfs/v3/filepathfilter"
	"github.com/git-lfs/git-lfs/v3/git"
	"github.com/git-lfs/git-lfs/v3/git/gitattr"
	"github.com/git-lfs/git-lfs/v3/subprocess"
	"github.com/git-lfs/git-lfs/v3/tr"
)

func runScanTree(cb GitScannerFoundPointer, ref string, filter *filepathfilter.Filter, gitEnv, osEnv config.Environment) error {
	// We don't use the nameMap approach here since that's imprecise when >1 file
	// can be using the same content
	treeShas, err := lsTreeBlobs(ref, func(t *git.TreeBlob) bool {
		return t != nil && t.Size < BlobSizeCutoff && filter.Allows(t.Filename)
	})
	if err != nil {
		return err
	}

	pcw, err := catFileBatchTree(treeShas, gitEnv, osEnv)
	if err != nil {
		return err
	}

	for p := range pcw.Results {
		cb(p, nil)
	}

	if err := pcw.Wait(); err != nil {
		cb(nil, err)
	}
	return nil
}

func runScanLFSFiles(cb GitScannerFoundPointer, ref string, filter *filepathfilter.Filter, gitEnv, osEnv config.Environment) error {
	var treeShas *TreeBlobChannelWrapper
	var err error
	if git.IsGitVersionAtLeast("2.42.0") {
		if filter != nil && (len(filter.Include()) != 0 || len(filter.Exclude()) != 0) && hasPromisorRemote(gitEnv) {
			return scanFilteredLFSIndex(cb, filter)
		}
		treeShas, err = lsFilesBlobs(func(t *git.TreeBlob) bool {
			return t != nil && t.Size < BlobSizeCutoff && filter.Allows(t.Filename)
		})
	} else {
		treeShas, err = lsTreeBlobs(ref, func(t *git.TreeBlob) bool {
			return t != nil && t.Size < BlobSizeCutoff && filter.Allows(t.Filename)
		})
	}
	// We don't use the nameMap approach here since that's imprecise when >1 file
	// can be using the same content
	if err != nil {
		return err
	}

	pcw, err := catFileBatchTree(treeShas, gitEnv, osEnv)
	if err != nil {
		return err
	}

	for p := range pcw.Results {
		cb(p, nil)
	}

	if err := pcw.Wait(); err != nil {
		cb(nil, err)
	}
	return nil
}

// Git recognizes both modern remote configuration and the original
// extensions.partialClone repository format.
func hasPromisorRemote(env config.Environment) bool {
	if remote, _ := env.Get("extensions.partialclone"); remote != "" {
		return true
	}
	for key, values := range env.All() {
		if !strings.HasPrefix(key, "remote.") {
			continue
		}
		if strings.HasSuffix(key, ".partialclonefilter") {
			return true
		}
		if strings.HasSuffix(key, ".promisor") {
			for _, value := range values {
				if config.Bool(value, true) {
					return true
				}
			}
		}
	}
	return false
}

// Git computes %(objectsize) by looking up the object, even when a caller
// will discard the path. In a partial clone that lookup can fetch a pack.
func scanFilteredLFSIndex(cb GitScannerFoundPointer, filter *filepathfilter.Filter) (err error) {
	cmd, err := git.CatFileBatchCommands()
	if err != nil {
		return err
	}
	diagnostics := make(chan []byte, 1)
	go func() {
		stderr, _ := io.ReadAll(io.LimitReader(cmd.Stderr, 8192))
		_, _ = io.Copy(io.Discard, cmd.Stderr)
		diagnostics <- stderr
	}()
	defer func() {
		cmd.Stdin.Close()
		stderr := <-diagnostics
		if waitErr := cmd.Wait(); waitErr != nil {
			if err == nil {
				err = waitErr
			}
			err = fmt.Errorf("git cat-file: %w: %s", err, strings.TrimSpace(string(stderr)))
		}
	}()

	blobs, err := lsBlobs(git.LsFilesLFSWithoutSizes, func(b *git.TreeBlob) bool {
		return b != nil && filter.Allows(b.Filename)
	})
	if err != nil {
		return err
	}
	for b := range blobs.Results {
		if err != nil {
			continue // Let the index reader finish and close its pipe.
		}
		var p *Pointer
		p, err = readFilteredLFSPointer(cmd, b.Oid)
		if err != nil {
			err = fmt.Errorf("reading Git blob %s: %w", b.Oid, err)
			cmd.Process.Kill() // The reader may still be writing a response.
		} else if p != nil {
			cb(&WrappedPointer{Name: b.Filename, Sha1: b.Oid, Pointer: p}, nil)
		}
	}
	if indexErr := blobs.Wait(); err == nil {
		err = indexErr
	}
	return err
}

func readFilteredLFSPointer(cmd *subprocess.BufferedCmd, oid string) (*Pointer, error) {
	if _, err := fmt.Fprintln(cmd.Stdin, "info", oid); err != nil {
		return nil, err
	}
	header, err := cmd.Stdout.ReadString('\n')
	if err != nil {
		return nil, err
	}
	sizeText, blob := strings.CutPrefix(strings.TrimSuffix(header, "\n"), "blob ")
	size, err := strconv.Atoi(sizeText)
	if !blob || err != nil || size < 0 {
		return nil, fmt.Errorf("unexpected cat-file response for %s: %q", oid, header)
	}
	if size >= BlobSizeCutoff {
		return nil, nil
	}

	if _, err := fmt.Fprintln(cmd.Stdin, "contents", oid); err != nil {
		return nil, err
	}
	contentHeader, err := cmd.Stdout.ReadString('\n')
	if err != nil {
		return nil, err
	}
	if contentHeader != header {
		return nil, fmt.Errorf("unexpected size for %s: %q", oid, contentHeader)
	}
	data := make([]byte, size+1)
	if _, err := io.ReadFull(cmd.Stdout, data); err != nil {
		return nil, err
	}
	if data[size] != '\n' {
		return nil, fmt.Errorf("missing cat-file delimiter for %s", oid)
	}
	p, _ := DecodePointer(bytes.NewReader(data[:size]))
	return p, nil
}

// catFileBatchTree() uses an ObjectDatabase from the
// github.com/git-lfs/gitobj/v2 package to get the contents of Git
// blob objects, given their SHA1s from git.TreeBlob structs, similar
// to the behaviour of 'git cat-file --batch'.
// Input git.TreeBlob structs should be sent over the treeblobs channel.
// The blob contents will be decoded as Git LFS pointers and any valid
// pointers will be returned as pointer.Pointer structs in a new channel.
func catFileBatchTree(treeblobs *TreeBlobChannelWrapper, gitEnv, osEnv config.Environment) (*PointerChannelWrapper, error) {
	scanner, err := NewPointerScanner(gitEnv, osEnv)
	if err != nil {
		return nil, err
	}

	pointers := make(chan *WrappedPointer, chanBufSize)
	errchan := make(chan error, 10) // Multiple errors possible

	go func() {
		hasNext := true
		for t := range treeblobs.Results {
			hasNext = scanner.Scan(t.Oid)

			if p := scanner.Pointer(); p != nil {
				p.Name = t.Filename
				pointers <- p
			}

			if err := scanner.Err(); err != nil {
				errchan <- err
			}

			if !hasNext {
				break
			}
		}

		// If the scanner quit early, we may still have treeblobs to
		// read, so waiting for it to close will cause a deadlock.
		if hasNext {
			// Deal with nested error from incoming treeblobs
			err := treeblobs.Wait()
			if err != nil {
				errchan <- err
			}
		}

		if err = scanner.Close(); err != nil {
			errchan <- err
		}

		close(pointers)
		close(errchan)
	}()

	return NewPointerChannelWrapper(pointers, errchan), nil
}

// Use ls-tree at ref to find a list of candidate tree blobs which might be lfs files
// The returned channel will be sent these blobs which should be sent to catFileBatchTree
// for final check & conversion to Pointer
func lsTreeBlobs(ref string, predicate func(*git.TreeBlob) bool) (*TreeBlobChannelWrapper, error) {
	return lsBlobs(func() (*subprocess.BufferedCmd, error) {
		return git.LsTree(ref)
	}, predicate)
}

func lsBlobs(backend func() (*subprocess.BufferedCmd, error), predicate func(*git.TreeBlob) bool) (*TreeBlobChannelWrapper, error) {
	cmd, err := backend()
	if err != nil {
		return nil, err
	}

	cmd.Stdin.Close()

	blobs := make(chan git.TreeBlob, chanBufSize)
	errchan := make(chan error, 1)

	go func() {
		scanner := git.NewLsTreeScanner(cmd.Stdout)
		for scanner.Scan() {
			if t := scanner.TreeBlob(); predicate(t) {
				blobs <- *t
			}
		}

		stderr, _ := io.ReadAll(io.LimitReader(cmd.Stderr, 8192))
		_, _ = io.Copy(io.Discard, cmd.Stderr)
		err := cmd.Wait()
		if err != nil {
			errchan <- errors.New(tr.Tr.Get("error in `git ls-tree`: %v %v", err, string(stderr)))
		}
		close(blobs)
		close(errchan)
	}()

	return NewTreeBlobChannelWrapper(blobs, errchan), nil
}

// Use ls-files at ref to find a list of candidate tree blobs which might be lfs files
// The returned channel will be sent these blobs which should be sent to catFileBatchTree
// for final check & conversion to Pointer
func lsFilesBlobs(predicate func(*git.TreeBlob) bool) (*TreeBlobChannelWrapper, error) {
	return lsBlobs(func() (*subprocess.BufferedCmd, error) {
		return git.LsFilesLFS()
	}, predicate)
}

func catFileBatchTreeForPointers(treeblobs *TreeBlobChannelWrapper, gitEnv, osEnv config.Environment) (map[string]*WrappedPointer, *filepathfilter.Filter, error) {
	pscanner, err := NewPointerScanner(gitEnv, osEnv)
	if err != nil {
		return nil, nil, err
	}
	oscanner, err := git.NewObjectScanner(gitEnv, osEnv)
	if err != nil {
		return nil, nil, err
	}

	pointers := make(map[string]*WrappedPointer)

	paths := make([]gitattr.AttributePath, 0)
	processor := gitattr.NewMacroProcessor()

	hasNext := true
	for t := range treeblobs.Results {
		if path.Base(t.Filename) == ".gitattributes" {
			hasNext = oscanner.Scan(t.Oid)

			if rdr := oscanner.Contents(); rdr != nil {
				paths = append(paths, gitattr.AttrPathsFromReader(
					processor,
					t.Filename,
					"",
					rdr,
					t.Filename == ".gitattributes", // Read macros from the top-level attributes
				)...)
			}

			if err := oscanner.Err(); err != nil {
				return nil, nil, err
			}
		} else if t.Size < BlobSizeCutoff {
			hasNext = pscanner.Scan(t.Oid)

			// It's intentional that we insert nil for
			// non-pointers; we want to keep track of them
			// as well as pointers.
			p := pscanner.Pointer()
			if p != nil {
				p.Name = t.Filename
			}
			pointers[t.Filename] = p

			if err := pscanner.Err(); err != nil {
				return nil, nil, err
			}
		} else {
			pointers[t.Filename] = nil
		}

		if !hasNext {
			break
		}
	}

	// If the scanner quit early, we may still have treeblobs to
	// read, so waiting for it to close will cause a deadlock.
	if hasNext {
		// Deal with nested error from incoming treeblobs
		err := treeblobs.Wait()
		if err != nil {
			return nil, nil, err
		}
	}

	if err = pscanner.Close(); err != nil {
		return nil, nil, err
	}
	if err = oscanner.Close(); err != nil {
		return nil, nil, err
	}

	includes := make([]filepathfilter.Pattern, 0, len(paths))
	excludes := make([]filepathfilter.Pattern, 0, len(paths))
	for _, path := range paths {
		// Convert all separators to `/` before creating a pattern to
		// avoid characters being escaped in situations like `subtree\*.md`
		pattern := filepathfilter.NewPattern(filepath.ToSlash(path.Path), filepathfilter.GitAttributes, gitEnv)
		if path.Tracked {
			includes = append(includes, pattern)
		} else {
			excludes = append(excludes, pattern)
		}
	}

	return pointers, filepathfilter.NewFromPatterns(includes, excludes, filepathfilter.DefaultValue(false)), nil
}

func runScanTreeForPointers(cb GitScannerFoundPointer, tree string, gitEnv, osEnv config.Environment) error {
	treeShas, err := lsTreeBlobs(tree, func(t *git.TreeBlob) bool {
		return t != nil && (t.Mode == 0100644 || t.Mode == 0100755)
	})
	if err != nil {
		return err
	}

	pointers, filter, err := catFileBatchTreeForPointers(treeShas, gitEnv, osEnv)
	if err != nil {
		return err
	}

	for name, p := range pointers {
		// This file matches the patterns in .gitattributes, so it
		// should be a pointer.  If it is not, then it is a plain Git
		// blob, which we report as an error.
		if filter.Allows(name) {
			if p == nil {
				cb(nil, errors.NewPointerScanError(errors.NewNotAPointerError(nil), tree, name))
			} else {
				cb(p, nil)
			}
		}
	}
	return nil
}
