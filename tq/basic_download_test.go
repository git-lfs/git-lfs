package tq

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/git-lfs/git-lfs/v3/errors"
	"github.com/git-lfs/git-lfs/v3/fs"
	"github.com/git-lfs/git-lfs/v3/lfsapi"
	"github.com/git-lfs/git-lfs/v3/lfshttp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBasicDownload404RetryConfig(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	tests := []struct {
		name              string
		gitConfig         map[string]string
		expectedRetriable bool
	}{
		{
			name:              "default retries on 404",
			gitConfig:         map[string]string{},
			expectedRetriable: true,
		},
		{
			name: "retryOnNotFound true retries on 404",
			gitConfig: map[string]string{
				"lfs.transfer.retryonnotfound": "true",
			},
			expectedRetriable: true,
		},
		{
			name: "retryOnNotFound false does not retry on 404",
			gitConfig: map[string]string{
				"lfs.transfer.retryonnotfound": "false",
			},
			expectedRetriable: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpDir := t.TempDir()
			cli := lfsapi.NewClient(lfshttp.NewContext(nil, nil, tt.gitConfig))
			defer cli.Close()
			filesystem := fs.New(cli.OSEnv(), tmpDir, tmpDir, filepath.Join(tmpDir, "lfs"), 0644)

			m := newConcreteManifest(filesystem, cli, "download", "origin")
			adapter := m.NewDownloadAdapter(BasicAdapterName)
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
				Oid:  "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
				Size: 4,
				Path: filepath.Join(tmpDir, "missing.bin"),
				Actions: map[string]*Action{
					"download": {
						Href: srv.URL + "/objects/missing",
					},
				},
			}

			results := adapter.Add(tr)
			res := <-results
			require.Error(t, res.Error)
			assert.Equal(t, tt.expectedRetriable, errors.IsRetriableError(res.Error))
		})
	}
}

type testAdapterConfig struct {
	apiClient           *lfsapi.Client
	remote              string
	concurrentTransfers int
}

func (c *testAdapterConfig) APIClient() *lfsapi.Client { return c.apiClient }
func (c *testAdapterConfig) Remote() string            { return c.remote }
func (c *testAdapterConfig) ConcurrentTransfers() int  { return c.concurrentTransfers }
