package lfs

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/git-lfs/git-lfs/v3/config"
	"github.com/git-lfs/git-lfs/v3/errors"
	"github.com/git-lfs/git-lfs/v3/git"
	"github.com/git-lfs/git-lfs/v3/subprocess"
	"github.com/git-lfs/git-lfs/v3/tr"
)

// runCatFileBatch reads blobs already selected by the size check. Native Git
// can read promisor packs added while this scan is in progress.
func runCatFileBatch(pointerCh chan *WrappedPointer, lockableCh chan string, lockableSet *lockableNameSet, revs *StringChannelWrapper, errCh chan error) error {
	cmd, err := git.CatFileContents()
	if err != nil {
		return err
	}
	go func() {
		defer close(pointerCh)
		defer close(lockableCh)
		defer close(errCh)
		var scanErr error
		for oid := range revs.Results {
			if scanErr != nil {
				continue // Drain the upstream producer before waiting for it.
			}
			var p *Pointer
			p, scanErr = readSmallPointer(cmd, oid)
			if scanErr != nil {
				errCh <- scanErr
				cmd.Process.Kill() // The child may still be writing an invalid response.
			} else if p != nil {
				pointerCh <- &WrappedPointer{Sha1: oid, Pointer: p}
			} else if name, ok := lockableSet.Check(oid); ok {
				lockableCh <- name
			}
		}
		cmd.Stdin.Close()
		if err := cmd.Wait(); err != nil {
			errCh <- err
		}
		if err := revs.Wait(); err != nil {
			errCh <- err
		}
	}()
	return nil
}

func readSmallPointer(cmd *subprocess.BufferedCmd, oid string) (*Pointer, error) {
	if _, err := io.WriteString(cmd.Stdin, oid+"\n"); err != nil {
		return nil, err
	}
	header, err := cmd.Stdout.ReadString('\n')
	if err != nil {
		return nil, err
	}
	size, err := strconv.Atoi(strings.TrimSuffix(header, "\n"))
	if err != nil || size < 0 || size >= BlobSizeCutoff {
		return nil, fmt.Errorf("unexpected cat-file response for %s: %q", oid, header)
	}
	data := make([]byte, size+1) // Git terminates the raw blob with a newline.
	if _, err := io.ReadFull(cmd.Stdout, data); err != nil {
		return nil, err
	}
	if data[size] != '\n' {
		return nil, fmt.Errorf("missing cat-file delimiter for %s", oid)
	}
	p, _ := DecodePointer(bytes.NewReader(data[:size]))
	return p, nil
}

type PointerScanner struct {
	scanner *git.ObjectScanner

	blobSha     string
	contentsSha string
	pointer     *WrappedPointer
	err         error
}

func NewPointerScanner(gitEnv, osEnv config.Environment) (*PointerScanner, error) {
	scanner, err := git.NewObjectScanner(gitEnv, osEnv)
	if err != nil {
		return nil, err
	}

	return &PointerScanner{scanner: scanner}, nil
}

func (s *PointerScanner) BlobSHA() string {
	return s.blobSha
}

func (s *PointerScanner) ContentsSha() string {
	return s.contentsSha
}

func (s *PointerScanner) Pointer() *WrappedPointer {
	return s.pointer
}

func (s *PointerScanner) Err() error {
	return s.err
}

func (s *PointerScanner) Scan(sha string) bool {
	s.pointer, s.err = nil, nil
	s.blobSha, s.contentsSha = "", ""

	b, c, p, err := s.next(sha)
	s.blobSha = b
	s.contentsSha = c
	s.pointer = p

	if err != nil {
		if err != io.EOF {
			s.err = err
		}
		return false
	}

	return true
}

func (s *PointerScanner) Close() error {
	return s.scanner.Close()
}

func (s *PointerScanner) next(blob string) (string, string, *WrappedPointer, error) {
	if !s.scanner.Scan(blob) {
		if err := s.scanner.Err(); err != nil {
			return "", "", nil, err
		}
		return "", "", nil, io.EOF
	}

	blobSha := s.scanner.Sha1()
	size := s.scanner.Size()

	sha := sha256.New()

	var buf *bytes.Buffer
	var to io.Writer = sha
	if size < BlobSizeCutoff {
		buf = bytes.NewBuffer(make([]byte, 0, size))
		to = io.MultiWriter(to, buf)
	}

	read, err := io.CopyN(to, s.scanner.Contents(), int64(size))
	if err != nil {
		return blobSha, "", nil, err
	}

	if int64(size) != read {
		return blobSha, "", nil, errors.New(tr.Tr.Get("expected %d bytes, read %d bytes", size, read))
	}

	var pointer *WrappedPointer
	var contentsSha string

	if size < BlobSizeCutoff {
		if p, err := DecodePointer(bytes.NewReader(buf.Bytes())); err != nil {
			contentsSha = fmt.Sprintf("%x", sha.Sum(nil))
		} else {
			pointer = &WrappedPointer{
				Sha1:    blobSha,
				Pointer: p,
			}
			contentsSha = p.Oid
		}
	} else {
		contentsSha = fmt.Sprintf("%x", sha.Sum(nil))
	}

	return blobSha, contentsSha, pointer, err
}
