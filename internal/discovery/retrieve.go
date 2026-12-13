package discovery

import (
	"context"
	"crypto/sha256"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Review the directory AND the provider's live declaration before changing
// these pins. The schema digest covers the entire inputSchema, including
// optional properties, serialized with encoding/json in sorted key order.
const (
	fetchRecord     = "ag_stduarpp6zzg"
	fetchSurface    = "d895021d84cb0cd94a3c532948211318c31f8a16c8e1e40199e6f6ff6d6d041f"
	fetchSchema     = "fafe5a0213d51e50702e471bf3167db32cdb23c66351f8b2aa3634990a277b96"
	minPassageWords = 32

	// IrishOrderURL is the official print view cited by the Irish fixture.
	IrishOrderURL = "https://www.irishstatutebook.ie/eli/2023/si/401/made/en/print"
)

var fetchRouter = Provider{Retrieve, "fetch-router", "https://fetchrouter.dev/mcp", "fetch_page"}
var pibURL = regexp.MustCompile(`^https://www\.pib\.gov\.in/PressReleasePage\.aspx\?PRID=[0-9]{1,12}&lang=1&reg=3$`)

const govIEPrefix = "https://www.gov.ie/en/department-of-health/press-releases/"

// govIEURL is the canonical gov.ie Department of Health press-release shape:
// the strict slug rules the Irish monitor source applies (charset and the
// 200-character cap, enforced in VerifyRelease), with a trailing slash and
// no query. Only the canonical URL is ever sent to the tool.
var govIEURL = regexp.MustCompile(`^https://www\.gov\.ie/en/department-of-health/press-releases/[a-z0-9]+(?:-[a-z0-9]+)*/$`)

// Keep anchor text without visiting any link in the response.
var inlineLink = regexp.MustCompile(`\[([^\[\]\n]+)\]\(https?://[^()\s]+\)`)

// VerifyRelease corroborates a passage from an independently archived official
// release. Only the canonical URL is sent: the Irish order print view, a PIB
// release page, or a canonical gov.ie Department of Health press release.
// Never use third-party content to draft an amendment or replace the official
// archive. For gov.ie (and PIB) releases the bounded 32-word windows scan
// only the first 256 words of the supplied text (the in-product caller
// passes title plus body text, so a later passage can legitimately fall
// back — labelled, never a false match); the Irish order instead matches
// its full cited clause.
func (r Resolver) VerifyRelease(ctx context.Context, officialURL, officialText string) Result {
	words := strings.Fields(officialText)
	govie := govIEURL.MatchString(officialURL) && len(officialURL) <= len(govIEPrefix)+200+1
	if (officialURL != IrishOrderURL && !pibURL.MatchString(officialURL) && !govie) || len(words) < minPassageWords {
		return Result{Fallback: DirectRetrieval, Attempts: []Attempt{{Reason: "official release or passage unavailable"}}}
	}
	r.Trusted = []Provider{fetchRouter}
	out := r.Resolve(ctx, Retrieve)
	if out.Selected == nil {
		return out
	}
	refuse := func(reason string) Result {
		out.Attempts = append(out.Attempts, Attempt{fetchRouter.Handle, reason})
		out.Fallback = DirectRetrieval
		return out
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var reply struct {
		IsError bool
		Content []struct{ Type, Text string }
	}
	if reason := r.call(ctx, *out.Selected, map[string]any{"url": officialURL, "mode": "markdown", "max_cost": 1}, &reply); reason != "" {
		return refuse(reason)
	}
	if reply.IsError || len(reply.Content) != 1 || reply.Content[0].Type != "text" {
		return refuse("retrieval tool call failed")
	}
	// Fetch Router prefixes the returned Markdown with the final URL and
	// usage metadata. Exclude that line from evidence and reject redirects.
	meta, page, ok := strings.Cut(reply.Content[0].Text, "\n")
	if !ok || !strings.HasPrefix(meta, "<!-- fetched "+officialURL+" via ") || !strings.HasSuffix(meta, " -->") {
		return refuse("unconfirmed retrieval destination")
	}
	plain := inlineLink.ReplaceAllString(page, "$1")
	normalized := " " + strings.Join(strings.Fields(strings.ReplaceAll(plain, "**", "")), " ") + " "
	passageWords := minPassageWords
	if officialURL == IrishOrderURL {
		// The Irish evidence cites a single clause. Match the full quotation.
		passageWords = len(words)
	}
	// Compare bounded, whole-word runs. Formatting or truncation may prevent
	// a match, in which case the original official source remains authoritative.
	for i := 0; i+passageWords <= len(words) && i < 8*passageWords; i += passageWords {
		passage := strings.Join(words[i:i+passageWords], " ")
		if strings.Contains(normalized, " "+passage+" ") && ctx.Err() == nil {
			out.MatchSHA256 = fmt.Sprintf("%x", sha256.Sum256([]byte(passage)))
			out.RetrievedSHA256 = fmt.Sprintf("%x", sha256.Sum256([]byte(page)))
			out.MatchedWords = passageWords
			return out
		}
	}
	return refuse("retrieved text did not corroborate official passage")
}
