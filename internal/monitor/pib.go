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

	"golang.org/x/net/html"
)

const listing = "https://www.pib.gov.in/allRel.aspx?lang=1&reg=3"

func release(id string) string {
	return "https://www.pib.gov.in/PressReleasePage.aspx?PRID=" + id + "&lang=1&reg=3"
}

var prid = regexp.MustCompile("^[0-9]{1,12}$")

// Shared by every source, so the wording names no publisher.
var errExtract = errors.New("official source requires manual extraction")
var errBackOff = errors.New("official source asked for fewer requests")

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

// PIB lists Detail links but exposes the article on its Page endpoint.
// Never send an arbitrary href or its query parameters to the transport.
func releases(body []byte) ([]string, error) {
	root, err := html.Parse(bytes.NewReader(body))
	if err != nil || !utf8.Valid(body) {
		return nil, errExtract
	}
	base, _ := url.Parse(listing)
	seen := map[string]bool{}
	var ids []string
	var none bool
	for n := range root.Descendants() {
		// The listing covers the current day in India, so it is empty overnight.
		if attr(n, "class") == "norecord" && strings.Contains(content(n), "No Release Found") {
			none = true
		}
		if n.Type != html.ElementNode || n.Data != "a" {
			continue
		}
		u, err := base.Parse(attr(n, "href"))
		if err != nil {
			continue
		}
		if u.Scheme != "https" || u.User != nil || u.Host != base.Host {
			continue
		}
		switch strings.ToLower(u.Path) {
		case "/pressreleasedetail.aspx", "/pressreleasepage.aspx", "/pressreleaseiframepage.aspx":
		default:
			continue
		}
		values := u.Query()["PRID"]
		if len(values) != 1 || !prid.MatchString(values[0]) {
			return nil, errExtract
		}
		id := values[0]
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
			if len(ids) > 512 {
				return nil, errExtract
			}
		}
	}
	if len(ids) == 0 && !none {
		return nil, errExtract
	}
	return ids, nil
}

func content(root *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			b.WriteString(n.Data)
			return
		}
		if n.Type != html.ElementNode {
			return
		}
		switch n.Data {
		case "style", "script", "nav", "noscript", "template":
			return
		case "div", "p", "br", "li", "h1", "h2", "h3", "td", "tr":
			b.WriteByte(' ')
			defer b.WriteByte(' ')
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(root)
	return strings.Join(strings.Fields(b.String()), " ")
}

var ist = time.FixedZone("IST", 19800)

func extract(body []byte) (string, time.Time, error) {
	root, err := html.Parse(bytes.NewReader(body))
	if err != nil || !utf8.Valid(body) {
		return "", time.Time{}, errExtract
	}
	var text string
	var published time.Time
	for n := range root.Descendants() {
		switch attr(n, "id") {
		case "pibReleaseBody":
			text = content(n)
		case "PrDateTime":
			stamp, _, _ := strings.Cut(content(n), " by ")
			published, _ = time.ParseInLocation("2 Jan 2006 3:04PM", strings.TrimSpace(strings.TrimPrefix(stamp, "Posted On:")), ist)
		}
	}
	if text == "" || published.IsZero() {
		return "", published, errExtract
	}
	return text, published, nil
}

// PMJAYReplay uses a synthetic listing and the unmodified public excerpt,
// never presenting the excerpt as a full capture of the original web page.
func PMJAYReplay(excerpt []byte, clock func() time.Time) http.RoundTripper {
	return replay{excerpt: bytes.Clone(excerpt), clock: clock, source: PIB}
}

type replay struct {
	excerpt []byte
	clock   func() time.Time
	source  Source
}

func (r replay) replaySource() Source {
	if r.source != nil {
		return r.source
	}
	return PIB
}

var launch = time.Date(2024, 10, 29, 15, 9, 0, 0, ist)

const launchID = "2069177"

// Pin the only plain-text source, per testdata/policy/evidence.json.
// All other releases, including replayed HTML, use the same PIB parser.
const excerptSHA256 = "c770a690d456a122ffdedf90b7062656c8992f6000ce5570fc37ac5de284f826"

func (r replay) RoundTrip(req *http.Request) (*http.Response, error) {
	if r.clock == nil {
		return nil, errors.New("missing replay clock")
	}
	var data []byte
	switch req.URL.String() {
	case listing:
		if r.clock().Before(launch) {
			return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody}, nil
		}
		data = []byte(`<a href="/PressReleaseDetail.aspx?PRID=2069177">Historical replay</a>`)
	case release(launchID):
		data = r.excerpt
	default:
		return nil, errors.New("unknown replay destination")
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(data))}, nil
}
