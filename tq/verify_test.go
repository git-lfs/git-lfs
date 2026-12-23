package tq

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/git-lfs/git-lfs/v3/creds"
	"github.com/git-lfs/git-lfs/v3/lfsapi"
	"github.com/git-lfs/git-lfs/v3/lfshttp"
	"github.com/stretchr/testify/assert"
)

func TestVerifyWithoutAction(t *testing.T) {
	c := lfsapi.NewClient(nil)
	tr := &Transfer{
		Oid:  "abc",
		Size: 123,
	}

	assert.Nil(t, verifyUpload(c, "origin", tr))
}

func TestVerifySuccess(t *testing.T) {
	var called uint32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.String() != "/verify" {
			w.WriteHeader(http.StatusNotFound)
			return
		}

		atomic.AddUint32(&called, 1)

		assert.Equal(t, "POST", r.Method)
		assert.Equal(t, "bar", r.Header.Get("Foo"))
		assert.Equal(t, "29", r.Header.Get("Content-Length"))
		assert.Equal(t, "application/vnd.git-lfs+json", r.Header.Get("Content-Type"))

		var tr Transfer
		assert.Nil(t, json.NewDecoder(r.Body).Decode(&tr))
		assert.Equal(t, "abcd1234", tr.Oid)
		assert.EqualValues(t, 123, tr.Size)
	}))
	defer srv.Close()

	// Set auth on the server URL but not on the /verify endpoint. Since auth
	// will cause the request to fail, this will test that the correct access
	// mode is being passed to `DoWithAuth()`
	c := lfsapi.NewClient(lfshttp.NewContext(nil, nil, map[string]string{
		"lfs.transfer.maxverifies":          "1",
		"lfs." + srv.URL + ".access":        "Basic",
		"lfs." + srv.URL + "/verify.access": "None",
	}))

	tr := &Transfer{
		Oid:  "abcd1234",
		Size: 123,
		Actions: map[string]*Action{
			"verify": &Action{
				Href: srv.URL + "/verify",
				Header: map[string]string{
					"foo": "bar",
				},
			},
		},
	}

	assert.Nil(t, verifyUpload(c, "origin", tr))
	assert.EqualValues(t, 1, called)
}

func TestVerifyRewritesHref(t *testing.T) {
	const href = "https://git.invalid:8443/verify?id=1"

	for desc, c := range map[string]struct {
		Config       map[string]string
		ExpectedPath string
	}{
		"insteadOf": {
			Config: map[string]string{
				"lfs.transfer.enablehrefrewrite": "true",
				"url.%s/fetch/.insteadof":        "https://git.invalid:8443/",
			},
			ExpectedPath: "/fetch/verify?id=1",
		},
		"pushInsteadOf takes precedence": {
			Config: map[string]string{
				"lfs.transfer.enablehrefrewrite": "true",
				"url.%s/fetch/.insteadof":        "https://git.invalid:8443/",
				"url.%s/push/.pushinsteadof":     "https://git.invalid:8443/",
			},
			ExpectedPath: "/push/verify?id=1",
		},
	} {
		t.Run(desc, func(t *testing.T) {
			var called uint32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				atomic.AddUint32(&called, 1)

				assert.Equal(t, "POST", r.Method)
				assert.Equal(t, c.ExpectedPath, r.URL.String())
				assert.Equal(t, "bar", r.Header.Get("Foo"))
			}))
			defer srv.Close()

			// Set auth on the original URL but not on the rewritten one.
			// Since no credentials are available, the request will fail
			// unless the access mode of the rewritten URL is used.
			config := map[string]string{
				"lfs." + href + ".access":                     "Basic",
				"lfs." + srv.URL + c.ExpectedPath + ".access": "None",
			}
			for key, value := range c.Config {
				config[strings.Replace(key, "%s", srv.URL, 1)] = value
			}

			client := lfsapi.NewClient(lfshttp.NewContext(nil, nil, config))
			client.Credentials = creds.NullCreds
			tr := &Transfer{
				Oid:  "abcd1234",
				Size: 123,
				Actions: map[string]*Action{
					"verify": &Action{
						Href:   href,
						Header: map[string]string{"foo": "bar"},
					},
				},
			}

			assert.Nil(t, verifyUpload(client, "origin", tr))
			assert.EqualValues(t, 1, called)
		})
	}
}

func TestVerifyHref(t *testing.T) {
	const href = "https://git.invalid:8443/verify?id=1"

	for desc, c := range map[string]struct {
		Enabled  string
		Base     string
		Expected string
	}{
		"rewriting disabled": {"false", "https://proxy.invalid/", href},
		"rewriting empty":    {"", "https://proxy.invalid/", href},
		"https":              {"true", "https://proxy.invalid/", "https://proxy.invalid/verify?id=1"},
		"http":               {"true", "http://proxy.invalid/", "http://proxy.invalid/verify?id=1"},
		"ssh":                {"true", "ssh://git@git.invalid/", href},
		"bare ssh":           {"true", "git@git.invalid:", href},
		"git":                {"true", "git://git.invalid/", href},
		"file":               {"true", "file:///srv/git/", href},
		"local path":         {"true", "/srv/git/", href},
	} {
		t.Run(desc, func(t *testing.T) {
			client := lfsapi.NewClient(lfshttp.NewContext(nil, nil, map[string]string{
				"lfs.transfer.enablehrefrewrite": c.Enabled,
				"url." + c.Base + ".insteadof":   "https://git.invalid:8443/",
			}))

			assert.Equal(t, c.Expected, verifyHref(client, href))
		})
	}
}
