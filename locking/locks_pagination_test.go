package locking

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/git-lfs/git-lfs/v3/config"
	"github.com/git-lfs/git-lfs/v3/git"
	"github.com/git-lfs/git-lfs/v3/lfsapi"
	"github.com/git-lfs/git-lfs/v3/lfshttp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newLockPaginationTestClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()

	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	lfsclient := lfsapi.NewClient(lfshttp.NewContext(nil, nil, map[string]string{
		"lfs.url": srv.URL + "/api",
	}))
	client := NewClient("", lfsclient, config.New())
	t.Cleanup(func() {
		_ = client.Close()
	})
	require.NoError(t, client.SetupFileCache(t.TempDir()))
	client.RemoteRef = &git.Ref{Name: "refs/heads/main"}
	return client
}

func writeJSONResponse(w http.ResponseWriter, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func TestSearchLocksPagination(t *testing.T) {
	var requests int32
	client := newLockPaginationTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&requests, 1)
		assert.Equal(t, "GET", r.Method)
		assert.Equal(t, "a.bin", r.URL.Query().Get("path"))

		switch r.URL.Query().Get("cursor") {
		case "":
			writeJSONResponse(w, &lockList{
				Locks:      []Lock{{Id: "1"}, {Id: "2"}},
				NextCursor: "2",
			})
		case "2":
			writeJSONResponse(w, &lockList{
				Locks:      []Lock{{Id: "3"}, {Id: "4"}},
				NextCursor: "4",
			})
		case "4":
			writeJSONResponse(w, &lockList{
				Locks: []Lock{{Id: "5"}},
			})
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	})

	locks, err := client.SearchLocks(map[string]string{"path": "a.bin"}, 0, false, false)
	require.NoError(t, err)
	assert.Equal(t, []Lock{
		{Id: "1"},
		{Id: "2"},
		{Id: "3"},
		{Id: "4"},
		{Id: "5"},
	}, locks)
	assert.Equal(t, int32(3), atomic.LoadInt32(&requests))
}

func TestSearchLocksDeduplicatesPageBoundaryLock(t *testing.T) {
	var requests int32
	client := newLockPaginationTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&requests, 1)
		assert.Equal(t, "GET", r.Method)

		switch r.URL.Query().Get("cursor") {
		case "":
			writeJSONResponse(w, &lockList{
				Locks:      []Lock{{Id: "1"}, {Id: "2"}},
				NextCursor: "2",
			})
		case "2":
			writeJSONResponse(w, &lockList{
				Locks: []Lock{{Id: "2"}, {Id: "3"}},
			})
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	})

	locks, err := client.SearchLocks(map[string]string{"path": "a.bin"}, 0, false, false)
	require.NoError(t, err)
	assert.Equal(t, []Lock{{Id: "1"}, {Id: "2"}, {Id: "3"}}, locks)
	assert.Equal(t, int32(2), atomic.LoadInt32(&requests))
}

func TestSearchLocksStopsOnRepeatedCursor(t *testing.T) {
	var requests int32
	var mu sync.Mutex
	cursors := make([]string, 0, 2)

	client := newLockPaginationTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&requests, 1)
		if n > 25 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		mu.Lock()
		cursors = append(cursors, r.URL.Query().Get("cursor"))
		mu.Unlock()
		writeJSONResponse(w, &lockList{
			Locks:      []Lock{{Id: fmt.Sprintf("%d", n), Path: "a.bin"}},
			NextCursor: "stuck",
		})
	})

	locks, err := client.SearchLocks(map[string]string{"path": "a.bin"}, 0, false, false)
	require.NoError(t, err)
	assert.Equal(t, []Lock{
		{Id: "1", Path: "a.bin"},
		{Id: "2", Path: "a.bin"},
	}, locks)
	assert.Equal(t, int32(2), atomic.LoadInt32(&requests))
	mu.Lock()
	assert.Equal(t, []string{"", "stuck"}, cursors)
	mu.Unlock()
}

func TestSearchLocksStopsOnCyclingCursor(t *testing.T) {
	ids := []string{"1", "2", "3"}
	nextCursors := []string{"a", "b", "a"}
	var requests int32

	client := newLockPaginationTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		n := int(atomic.AddInt32(&requests, 1))
		if n > len(ids) {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		writeJSONResponse(w, &lockList{
			Locks:      []Lock{{Id: ids[n-1]}},
			NextCursor: nextCursors[n-1],
		})
	})

	locks, err := client.SearchLocks(map[string]string{"path": "a.bin"}, 0, false, false)
	require.NoError(t, err)
	assert.Equal(t, []Lock{{Id: "1"}, {Id: "2"}, {Id: "3"}}, locks)
	assert.Equal(t, int32(3), atomic.LoadInt32(&requests))
}

func TestSearchLocksStopsWhenPageHasNoNewLocks(t *testing.T) {
	var requests int32
	client := newLockPaginationTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&requests, 1)
		if n > 25 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		writeJSONResponse(w, &lockList{
			Locks:      []Lock{{Id: "1", Path: "a.bin"}},
			NextCursor: fmt.Sprintf("fresh-%d", n),
		})
	})

	locks, err := client.SearchLocks(map[string]string{"path": "a.bin"}, 0, false, false)
	require.NoError(t, err)
	assert.Equal(t, []Lock{{Id: "1", Path: "a.bin"}}, locks)
	assert.Equal(t, int32(2), atomic.LoadInt32(&requests))
}

func TestSearchLocksStopsOnEmptyPage(t *testing.T) {
	var requests int32
	client := newLockPaginationTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&requests, 1)
		if n > 25 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		writeJSONResponse(w, &lockList{
			Locks:      []Lock{},
			NextCursor: "next",
		})
	})

	locks, err := client.SearchLocks(map[string]string{"path": "a.bin"}, 0, false, false)
	require.NoError(t, err)
	assert.Empty(t, locks)
	assert.Equal(t, int32(1), atomic.LoadInt32(&requests))
}

func TestSearchLocksStopsAtRequestLimit(t *testing.T) {
	var requests int32
	client := newLockPaginationTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&requests, 1)
		if n > maxLockListRequests+5 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		writeJSONResponse(w, &lockList{
			Locks:      []Lock{{Id: fmt.Sprintf("%d", n)}},
			NextCursor: fmt.Sprintf("next-%d", n),
		})
	})

	locks, err := client.SearchLocks(nil, 0, false, false)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "pagination exceeded")
	assert.Empty(t, locks)
	assert.Equal(t, int32(maxLockListRequests), atomic.LoadInt32(&requests))

	cacheFile, err := client.prepareCacheDirectory("remote")
	require.NoError(t, err)
	_, statErr := os.Stat(cacheFile)
	assert.True(t, os.IsNotExist(statErr))
}

func TestSearchLocksVerifiablePagination(t *testing.T) {
	var requests int32
	var mu sync.Mutex
	cursors := make([]string, 0, 3)

	client := newLockPaginationTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&requests, 1)
		assert.Equal(t, "POST", r.Method)
		assert.Equal(t, "/api/locks/verify", r.URL.Path)

		body := lockVerifiableRequest{}
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		mu.Lock()
		cursors = append(cursors, body.Cursor)
		mu.Unlock()

		switch body.Cursor {
		case "":
			writeJSONResponse(w, &lockVerifiableList{
				Ours:       []Lock{{Id: "1", Path: "ours-1"}},
				Theirs:     []Lock{{Id: "2", Path: "theirs-1"}},
				NextCursor: "2",
			})
		case "2":
			writeJSONResponse(w, &lockVerifiableList{
				Ours:       []Lock{{Id: "3", Path: "ours-2"}},
				Theirs:     []Lock{{Id: "4", Path: "theirs-2"}},
				NextCursor: "4",
			})
		case "4":
			writeJSONResponse(w, &lockVerifiableList{
				Ours: []Lock{{Id: "5", Path: "ours-3"}},
			})
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	})

	ourLocks, theirLocks, err := client.SearchLocksVerifiable(0, false)
	require.NoError(t, err)
	assert.Equal(t, []Lock{
		{Id: "1", Path: "ours-1"},
		{Id: "3", Path: "ours-2"},
		{Id: "5", Path: "ours-3"},
	}, ourLocks)
	assert.Equal(t, []Lock{
		{Id: "2", Path: "theirs-1"},
		{Id: "4", Path: "theirs-2"},
	}, theirLocks)
	assert.Equal(t, int32(3), atomic.LoadInt32(&requests))
	mu.Lock()
	assert.Equal(t, []string{"", "2", "4"}, cursors)
	mu.Unlock()
}

func TestSearchLocksVerifiableStopsOnRepeatedCursor(t *testing.T) {
	var requests int32
	var mu sync.Mutex
	cursors := make([]string, 0, 2)

	client := newLockPaginationTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&requests, 1)
		if n > 25 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		body := lockVerifiableRequest{}
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		mu.Lock()
		cursors = append(cursors, body.Cursor)
		mu.Unlock()
		writeJSONResponse(w, &lockVerifiableList{
			Ours:       []Lock{{Id: fmt.Sprintf("%d", n), Path: "ours"}},
			NextCursor: "stuck",
		})
	})

	ourLocks, theirLocks, err := client.SearchLocksVerifiable(0, false)
	require.NoError(t, err)
	assert.Equal(t, []Lock{
		{Id: "1", Path: "ours"},
		{Id: "2", Path: "ours"},
	}, ourLocks)
	assert.Empty(t, theirLocks)
	assert.Equal(t, int32(2), atomic.LoadInt32(&requests))
	mu.Lock()
	assert.Equal(t, []string{"", "stuck"}, cursors)
	mu.Unlock()

	cacheFile, err := client.prepareCacheDirectory("verifiable")
	require.NoError(t, err)
	_, statErr := os.Stat(cacheFile)
	assert.True(t, os.IsNotExist(statErr))
	assert.Empty(t, client.cache.Locks())
}

func TestSearchLocksVerifiableStopsWhenPageHasNoNewLocks(t *testing.T) {
	var requests int32
	client := newLockPaginationTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&requests, 1)
		if n > 25 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		writeJSONResponse(w, &lockVerifiableList{
			Ours:       []Lock{{Id: "1", Path: "ours"}},
			Theirs:     []Lock{{Id: "2", Path: "theirs"}},
			NextCursor: fmt.Sprintf("fresh-%d", n),
		})
	})

	ourLocks, theirLocks, err := client.SearchLocksVerifiable(0, false)
	require.NoError(t, err)
	assert.Equal(t, []Lock{{Id: "1", Path: "ours"}}, ourLocks)
	assert.Equal(t, []Lock{{Id: "2", Path: "theirs"}}, theirLocks)
	assert.Equal(t, int32(2), atomic.LoadInt32(&requests))
}

func TestSearchLocksVerifiableStopsOnEmptyPage(t *testing.T) {
	var requests int32
	client := newLockPaginationTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&requests, 1)
		if n > 25 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		writeJSONResponse(w, &lockVerifiableList{
			Ours:       []Lock{},
			Theirs:     []Lock{},
			NextCursor: "next",
		})
	})

	ourLocks, theirLocks, err := client.SearchLocksVerifiable(0, false)
	require.NoError(t, err)
	assert.Empty(t, ourLocks)
	assert.Empty(t, theirLocks)
	assert.Equal(t, int32(1), atomic.LoadInt32(&requests))
}

func TestSearchLocksVerifiableStopsAtRequestLimit(t *testing.T) {
	var requests int32
	client := newLockPaginationTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&requests, 1)
		if n > maxLockListRequests+5 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		writeJSONResponse(w, &lockVerifiableList{
			Ours:       []Lock{{Id: fmt.Sprintf("%d", n), Path: "ours"}},
			NextCursor: fmt.Sprintf("next-%d", n),
		})
	})

	ourLocks, theirLocks, err := client.SearchLocksVerifiable(0, false)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "pagination exceeded")
	assert.Empty(t, ourLocks)
	assert.Empty(t, theirLocks)
	assert.Equal(t, int32(maxLockListRequests), atomic.LoadInt32(&requests))

	cacheFile, err := client.prepareCacheDirectory("verifiable")
	require.NoError(t, err)
	_, statErr := os.Stat(cacheFile)
	assert.True(t, os.IsNotExist(statErr))
}
