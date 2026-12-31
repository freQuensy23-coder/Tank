package main

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

var (
	fileOnBranch = regexp.MustCompile(`^(raw\.githubusercontent\.com/|github\.com/)([^/]+/[^/]+)/((?:blob/|raw/)?(?:refs/heads/)?)([^/]+)/(.+)$`)
	fileByAPI    = regexp.MustCompile(`^api\.github\.com/repos/([^/]+/[^/]+)/contents/(.+)$`)
	commitName   = regexp.MustCompile(`^[0-9a-f]{40}$`)
	commitInFeed = regexp.MustCompile(`(?s)<entry>.*?Commit/([0-9a-f]{40})</id>.*?<updated>([^<]+)</updated>`)
)

// fileOfTheDay asks for a file on a branch of GitHub as it was at the present of the world, because a branch always
// shows the file of today. It says no when the file did not exist yet or its history is not known.
func (s *Server) fileOfTheDay(address *url.URL, now time.Time) bool {
	where := address.Host + address.Path
	if found := fileByAPI.FindStringSubmatch(where); found != nil {
		query := address.Query()
		branch := query.Get("ref")
		if branch == "" {
			branch = "HEAD"
		}
		commit, ok := s.commitAt(found[1], branch, found[2], now)
		if ok {
			query.Set("ref", commit)
			address.RawQuery = query.Encode()
		}
		return ok
	}
	found := fileOnBranch.FindStringSubmatch(where)
	if found == nil || found[1] == "github.com/" && !strings.HasPrefix(found[3], "blob/") && !strings.HasPrefix(found[3], "raw/") {
		return true
	}
	commit, ok := s.commitAt(found[2], found[4], found[5], now)
	if ok {
		kind := strings.TrimSuffix(found[3], "refs/heads/")
		address.Path, address.RawPath = "/"+found[2]+"/"+kind+commit+"/"+found[5], ""
	}
	return ok
}

func (s *Server) commitAt(repository, branch, file string, now time.Time) (string, bool) {
	if commitName.MatchString(branch) {
		return branch, true
	}
	history := url.URL{Scheme: "https", Host: "github.com", Path: "/" + repository + "/commits/" + branch + "/" + strings.TrimSuffix(file, "/") + ".atom"}
	page, feed, _ := s.live.get(http.MethodGet, history.String(), http.Header{}, nil)
	if page.Status != http.StatusOK {
		return "", false
	}
	for _, one := range commitInFeed.FindAllSubmatch(feed, -1) {
		if at, ok := parseMoment(string(one[2])); ok && !at.After(now) {
			return string(one[1]), true
		}
	}
	return "", false
}
