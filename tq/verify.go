package tq

import (
	"net/http"

	"github.com/git-lfs/git-lfs/v3/lfsapi"
	"github.com/rubyist/tracerx"
)

const (
	maxVerifiesConfigKey     = "lfs.transfer.maxverifies"
	defaultMaxVerifyAttempts = 3
)

func verifyUpload(c *lfsapi.Client, remote string, t *Transfer) error {
	action, err := t.Actions.Get("verify")
	if err != nil {
		return err
	}
	if action == nil {
		return nil
	}

	href := verifyHref(c, action.Href)

	req, err := http.NewRequest("POST", href, nil)
	if err != nil {
		return err
	}

	err = lfsapi.MarshalToRequest(req, struct {
		Oid  string `json:"oid"`
		Size int64  `json:"size"`
	}{Oid: t.Oid, Size: t.Size})
	if err != nil {
		return err
	}

	req.Header.Set("Content-Type", "application/vnd.git-lfs+json")
	req.Header.Set("Accept", "application/vnd.git-lfs+json")
	for key, value := range action.Header {
		req.Header.Set(key, value)
	}

	mv := c.GitEnv().Int(maxVerifiesConfigKey, defaultMaxVerifyAttempts)
	mv = max(defaultMaxVerifyAttempts, mv)
	req = c.LogRequest(req, "lfs.verify")

	for i := 1; i <= mv; i++ {
		tracerx.Printf("tq: verify %s attempt #%d (max: %d)", t.Oid[:7], i, mv)

		var res *http.Response
		if t.Authenticated {
			res, err = c.Do(req)
		} else {
			res, err = c.DoWithAuth(remote, c.Endpoints.AccessFor(href), req)
		}

		if err != nil {
			tracerx.Printf("tq: verify err: %+v", err.Error())
		} else {
			err = res.Body.Close()
			break
		}
	}
	return err
}

// verifyHref returns the URL to which a verification request should be sent,
// after applying any "url.*.insteadOf" and "url.*.pushInsteadOf" rules if
// "lfs.transfer.enableHrefRewrite" is set.  As verifyUpload() always makes its
// requests over HTTP(S), a rule which changes the URL's protocol to any other
// is ignored.
func verifyHref(c *lfsapi.Client, href string) string {
	if !c.GitEnv().Bool(enableHrefRewriteKey, defaultEnableHrefRewrite) {
		return href
	}

	// Check the rewritten URL as it was before NewEndpoint() converted it,
	// as that method turns SSH and Git URLs into HTTP(S) ones.
	endpoint := c.Endpoints.NewEndpoint(Upload.String(), href)
	if !httpRE.MatchString(endpoint.OriginalUrl) {
		return href
	}
	return endpoint.Url
}
