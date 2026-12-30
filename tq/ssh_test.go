package tq

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/git-lfs/git-lfs/v3/errors"
	"github.com/git-lfs/git-lfs/v3/fs"
	"github.com/git-lfs/git-lfs/v3/lfsapi"
	"github.com/git-lfs/git-lfs/v3/lfshttp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSSHAdapterWorkerStartingNilTransfer(t *testing.T) {
	a := &SSHAdapter{
		adapterBase: newAdapterBase(nil, SSHAdapterName, Download, nil),
		transfer:    nil,
	}
	a.transferImpl = a

	_, err := a.WorkerStarting(0)
	assert.NotNil(t, err)
	assert.Contains(t, err.Error(), "SSH transfer adapter")
}

// writeFakeSSHScript creates a shell script that acts as an SSH transport
// speaking the git-lfs-transfer v1 pkt-line protocol for unit tests.
func writeFakeSSHScript(t *testing.T, scriptBody string) string {
	t.Helper()
	scriptPath := filepath.Join(t.TempDir(), "fake-ssh.sh")
	err := os.WriteFile(scriptPath, []byte("#!/bin/sh\n"+scriptBody), 0755)
	require.NoError(t, err)
	return scriptPath
}

func TestSSHBatchClientDownloadNoop(t *testing.T) {
	presentOID := "1111111111111111111111111111111111111111111111111111111111111111"
	missingOID := "2222222222222222222222222222222222222222222222222222222222222222"

	script := writeFakeSSHScript(t, fmt.Sprintf(`
python3 -c '
import sys

def pkt(s):
    b = s.encode()
    return f"{len(b)+4:04x}".encode() + b

def read_pkt():
    hdr = sys.stdin.buffer.read(4)
    if not hdr:
        return None
    n = int(hdr, 16)
    if n == 0:
        return b""
    if n == 1:
        return b"\x01"
    return sys.stdin.buffer.read(n - 4)

sys.stdout.buffer.write(pkt("version=1\n") + b"0000")
sys.stdout.buffer.flush()

while True:
    cmd = read_pkt()
    if cmd is None:
        break
    cmd = cmd.decode().strip()
    while True:
        p = read_pkt()
        if p in (None, b""):
            break
    if cmd == "version 1":
        sys.stdout.buffer.write(pkt("status 200\n") + b"0000")
    elif cmd == "batch":
        sys.stdout.buffer.write(
            pkt("status 200\n") +
            pkt("hash-algo=sha256\n") +
            b"0001" +
            pkt("%s 10 download\n") +
            pkt("%s 20 noop\n") +
            b"0000"
        )
    elif cmd == "quit":
        sys.stdout.buffer.write(pkt("status 200\n") + b"0000")
        sys.stdout.buffer.flush()
        break
    sys.stdout.buffer.flush()
'
`, presentOID, missingOID))

	cli := lfsapi.NewClient(lfshttp.NewContext(nil, map[string]string{
		"GIT_SSH_COMMAND": script,
	}, map[string]string{
		"lfs.url": "ssh://git@example.com/repo.git",
	}))
	defer cli.Close()

	sshTransfer := cli.SSHTransfer("download", "origin")
	require.NotNil(t, sshTransfer)

	client := &SSHBatchClient{
		maxRetries: 1,
		transfer:   sshTransfer,
	}

	bRes, err := client.Batch("origin", &batchRequest{
		Operation: "download",
		Objects: []*Transfer{
			{Oid: presentOID, Size: 10},
			{Oid: missingOID, Size: 20},
		},
	})
	require.NoError(t, err)
	require.Len(t, bRes.Objects, 2)

	byOID := map[string]*Transfer{}
	for _, obj := range bRes.Objects {
		byOID[obj.Oid] = obj
	}
	assert.Contains(t, byOID[presentOID].Actions, "download")
	assert.Empty(t, byOID[missingOID].Actions)
}

func TestSSHAdapterDownload404RetryConfig(t *testing.T) {
	missingOID := "3333333333333333333333333333333333333333333333333333333333333333"

	script := writeFakeSSHScript(t, `
python3 -c '
import sys

def pkt(s):
    b = s.encode()
    return f"{len(b)+4:04x}".encode() + b

def read_pkt():
    hdr = sys.stdin.buffer.read(4)
    if not hdr:
        return None
    n = int(hdr, 16)
    if n == 0:
        return b""
    if n == 1:
        return b"\x01"
    return sys.stdin.buffer.read(n - 4)

sys.stdout.buffer.write(pkt("version=1\n") + b"0000")
sys.stdout.buffer.flush()

while True:
    cmd = read_pkt()
    if cmd is None:
        break
    cmd = cmd.decode().strip()
    while True:
        p = read_pkt()
        if p in (None, b""):
            break
    if cmd == "version 1":
        sys.stdout.buffer.write(pkt("status 200\n") + b"0000")
    elif cmd.startswith("get-object "):
        sys.stdout.buffer.write(
            pkt("status 404\n") +
            b"0001" +
            pkt("not found") +
            b"0000"
        )
    elif cmd == "quit":
        sys.stdout.buffer.write(pkt("status 200\n") + b"0000")
        sys.stdout.buffer.flush()
        break
    sys.stdout.buffer.flush()
'
`)

	tests := []struct {
		name              string
		gitConfig         map[string]string
		expectedRetriable bool
	}{
		{
			name: "default retries on 404",
			gitConfig: map[string]string{
				"lfs.url": "ssh://git@example.com/repo.git",
			},
			expectedRetriable: true,
		},
		{
			name: "retryOnNotFound false does not retry on 404",
			gitConfig: map[string]string{
				"lfs.url":                      "ssh://git@example.com/repo.git",
				"lfs.transfer.retryonnotfound": "false",
			},
			expectedRetriable: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpDir := t.TempDir()
			cli := lfsapi.NewClient(lfshttp.NewContext(nil, map[string]string{
				"GIT_SSH_COMMAND": script,
			}, tt.gitConfig))
			defer cli.Close()
			filesystem := fs.New(cli.OSEnv(), tmpDir, tmpDir, filepath.Join(tmpDir, "lfs"), 0644)

			m := newConcreteManifest(filesystem, cli, "download", "origin")
			adapter := m.NewDownloadAdapter(SSHAdapterName)
			require.NotNil(t, adapter)

			cfg := &testAdapterConfig{
				apiClient:           cli,
				remote:              "origin",
				concurrentTransfers: 1,
			}
			require.NoError(t, adapter.Begin(cfg, nil))
			defer adapter.End()

			tr := &Transfer{
				Name: "missing.bin",
				Oid:  missingOID,
				Size: 4,
				Path: filepath.Join(tmpDir, "missing.bin"),
				Actions: map[string]*Action{
					"download": {},
				},
			}

			results := adapter.Add(tr)
			res := <-results
			require.Error(t, res.Error)
			assert.Equal(t, tt.expectedRetriable, errors.IsRetriableError(res.Error))
			assert.Contains(t, res.Error.Error(), "404")
		})
	}
}
