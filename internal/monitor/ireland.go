package monitor

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nrynss/ripple/internal/documents"
	"golang.org/x/net/html"
)

// Irish is the Department of Health source on gov.ie. The old
// press-releases index redirects to a generic search, so the listing is
// the department page, whose Press Releases section links its releases.
var Irish Source = irishSource{}

type irishSource struct{}

const (
	irishListing = "https://www.gov.ie/en/department-of-health/"
	irishHost    = "www.gov.ie"
	// irishPrefix is the path between the department and a release slug,
	// including the trailing slash.
	irishPrefix = "/en/department-of-health/press-releases/"
	irishUA     = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0 Safari/537.36"
)

var irishSlug = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

// Slugs are capped at 200 characters (the pinned release slug is 94).
const irishSlugMax = 200

func (irishSource) Name() string      { return "Irish Department of Health" }
func (irishSource) Listing() string   { return irishListing }
func (irishSource) UserAgent() string { return irishUA }
func (irishSource) HTTP1Only() bool   { return true }

func irishDocumentURL(slug string) string {
	return "https://www.gov.ie" + irishPrefix + slug + "/"
}

func (irishSource) DocumentURL(id string) (string, error) {
	if len(id) > irishSlugMax || !irishSlug.MatchString(id) {
		return "", errExtract
	}
	return irishDocumentURL(id), nil
}

func (s irishSource) Canonical(id, url string) bool {
	canonical, err := s.DocumentURL(id)
	return err == nil && canonical == url
}

// IDs lists department press-release slugs. Only canonical gov.ie release
// links count; a slug-shaped path that is not a valid slug fails the whole
// listing, as a malformed PRID does for PIB, so a changed layout surfaces
// for review instead of being silently skipped.
func (irishSource) IDs(body []byte) ([]string, error) {
	root, err := html.Parse(bytes.NewReader(body))
	if err != nil || !utf8.Valid(body) {
		return nil, errExtract
	}
	base, _ := url.Parse(irishListing)
	seen := map[string]bool{}
	var ids []string
	for n := range root.Descendants() {
		if n.Type != html.ElementNode || n.Data != "a" {
			continue
		}
		u, err := base.Parse(attr(n, "href"))
		if err != nil {
			continue
		}
		if u.Scheme != "https" || u.User != nil || u.Host != irishHost {
			continue
		}
		if !strings.HasPrefix(u.Path, irishPrefix) {
			continue
		}
		slug := strings.TrimSuffix(u.Path[len(irishPrefix):], "/")
		if slug == "" {
			continue // the bare press-releases index, e.g. "View all"
		}
		if len(slug) > irishSlugMax || !irishSlug.MatchString(slug) {
			return nil, errExtract
		}
		if !seen[slug] {
			seen[slug] = true
			ids = append(ids, slug)
			if len(ids) > 512 {
				return nil, errExtract
			}
		}
	}
	if len(ids) == 0 {
		return nil, errExtract
	}
	return ids, nil
}

const (
	irishPinnedSlug = "minister-for-health-encourages-families-to-register-for-free-gp-care-for-children-aged-6-and-7"
	// Digest of testdata/policy/ireland/doh-release-2023.txt, per
	// docs/sources-ireland.md.
	irishPinnedSHA256 = "5d87d184431599270711ef4805689ef1e76dfe9498fb096bf5e277e7505ac3b2"
)

var irishPinnedPublished, _ = time.Parse(time.RFC3339, "2023-08-11T08:00:00+01:00")

func (irishSource) Passage(id string, body []byte, historical bool) (string, time.Time, error) {
	if historical && id == irishPinnedSlug && documents.Digest(body) == irishPinnedSHA256 {
		return strings.TrimSpace(string(body)), irishPinnedPublished, nil
	}
	root, err := html.Parse(bytes.NewReader(body))
	if err != nil || !utf8.Valid(body) {
		return "", time.Time{}, errExtract
	}
	var title, text string
	var published time.Time
	foundTitle, foundBody, foundPublished := false, false, false
	for n := range root.Descendants() {
		if !foundTitle && n.Type == html.ElementNode && n.Data == "h1" {
			title, foundTitle = content(n), true
		}
		if !foundPublished && n.Type == html.ElementNode && n.Data == "li" && strings.HasPrefix(content(n), "Published on:") {
			foundPublished = true
			if stamp := timeAttr(n); stamp != "" {
				published, _ = time.Parse(time.RFC3339, stamp)
			}
		}
		if !foundBody && n.Type == html.ElementNode && n.Data == "div" && hasClass(n, "rich-text") {
			text, foundBody = content(n), true
		}
		if foundTitle && foundBody && foundPublished {
			break
		}
	}
	if !foundTitle || !foundBody || !foundPublished || title == "" || text == "" || published.IsZero() {
		return "", time.Time{}, errExtract
	}
	return strings.Join(nonEmpty(title, text), " "), published, nil
}

func nonEmpty(values ...string) []string {
	var out []string
	for _, v := range values {
		if v != "" {
			out = append(out, v)
		}
	}
	return out
}

func hasClass(n *html.Node, class string) bool {
	for _, token := range strings.Fields(attr(n, "class")) {
		if token == class {
			return true
		}
	}
	return false
}

func timeAttr(li *html.Node) string {
	for n := range li.Descendants() {
		if n.Type == html.ElementNode && n.Data == "time" {
			if stamp := attr(n, "datetime"); stamp != "" {
				return stamp
			}
		}
	}
	return ""
}

// IrishReplay mirrors PMJAYReplay for the pinned 2023 release: before its
// published instant the listing is empty, at or after it the listing holds
// only that release, served as the pinned plain text.
func IrishReplay(excerpt []byte, clock func() time.Time) http.RoundTripper {
	return irishReplay{excerpt: bytes.Clone(excerpt), clock: clock, source: Irish}
}

type irishReplay struct {
	excerpt []byte
	clock   func() time.Time
	source  Source
}

func (r irishReplay) replaySource() Source { return r.source }

func (r irishReplay) RoundTrip(req *http.Request) (*http.Response, error) {
	if r.clock == nil {
		return nil, errors.New("missing replay clock")
	}
	var data []byte
	switch req.URL.String() {
	case irishListing:
		if r.clock().Before(irishPinnedPublished) {
			return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody}, nil
		}
		data = []byte(`<a href="/en/department-of-health/press-releases/` + irishPinnedSlug + `/">Historical replay</a>`)
	case irishDocumentURL(irishPinnedSlug):
		data = r.excerpt
	default:
		return nil, errors.New("unknown replay destination")
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(data))}, nil
}
