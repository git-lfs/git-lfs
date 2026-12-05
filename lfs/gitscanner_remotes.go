package lfs

import (
	"github.com/git-lfs/git-lfs/v3/git"
	"github.com/git-lfs/git-lfs/v3/tools"
)

// Exclude a cached commit only when the receiving repository advertises it.
// A renamed remote, a separate push URL, or a force-push can leave stale
// remote-tracking branches pointing at commits absent from the receiver.
func calcSkippedRefs(remote string) []string {
	cached, err := git.CachedRemoteRefs(remote)
	if err != nil || len(cached) == 0 {
		return nil
	}
	urls, err := git.RemoteURLs(true)
	if err != nil || len(urls[remote]) != 1 {
		return nil
	}
	actual, err := git.RemoteRefs(urls[remote][0], false)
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
