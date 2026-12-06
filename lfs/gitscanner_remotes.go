package lfs

import (
	"github.com/git-lfs/git-lfs/v3/config"
	"github.com/git-lfs/git-lfs/v3/git"
	"github.com/git-lfs/git-lfs/v3/tools"
)

// Exclude a cached commit only when the receiving repository advertises it.
// A renamed remote, a separate push URL, or a force-push can leave stale
// remote-tracking branches pointing at commits absent from the receiver.
func calcSkippedRefs(env config.Environment, remote, pushURL string) []string {
	// A configured pack command can serve a different repository at the
	// same URL. An independent ls-remote would then prove the wrong history.
	for _, setting := range []string{"uploadpack", "receivepack"} {
		if _, ok := env.Get("remote." + remote + "." + setting); ok {
			return nil
		}
	}
	cached, err := git.CachedRemoteRefs(remote)
	if err != nil || len(cached) == 0 {
		return nil
	}
	actual, err := git.PushRemoteRefs(remote, pushURL)
	if err != nil {
		return nil
	}

	advertised := tools.NewStringSet()
	for _, ref := range actual {
		advertised.Add(ref.Sha)
	}
	var exclude []string
	for _, ref := range cached {
		if advertised.Contains(ref.Sha) {
			exclude = append(exclude, "^"+ref.Sha)
		}
	}
	return exclude
}
