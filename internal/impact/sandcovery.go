package impact

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/nrynss/keel/sandbox/sandcovery"
)

const (
	sandcoveryURL = "https://www.sandcovery.com/api/v1"
	// A sandbox never outlives a day from its creation, so older records
	// cannot describe an allocation that is still in question.
	maxSandboxLife = 24 * time.Hour
	// Allows for clock differences and for the provider's own teardown.
	settleGrace = time.Minute
	maxPages    = 50
)

// Sandcovery adds the account listing that Keel's provider leaves to its
// caller. It shows whether a create with a lost reply left anything running.
type Sandcovery struct {
	*sandcovery.Provider
	list   string
	key    string
	client *http.Client
}

func NewSandcoveryProvider(cfg sandcovery.Config) (*Sandcovery, error) {
	provider, err := sandcovery.New(cfg)
	if err != nil {
		return nil, err
	}
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		base = sandcoveryURL
	}
	client := http.Client{}
	if cfg.HTTPClient != nil {
		client = *cfg.HTTPClient
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Sandcovery{Provider: provider, list: base + "/sandboxes", key: strings.TrimSpace(cfg.APIKey), client: &client}, nil
}

// SandboxRecord is the provider's own account of one sandbox.
type SandboxRecord struct {
	ID        string     `json:"id"`
	Status    string     `json:"status"`
	CreatedAt time.Time  `json:"created_at"`
	ExpiresAt time.Time  `json:"expires_at"`
	EndedAt   *time.Time `json:"ended_at"`
	EndReason string     `json:"end_reason"`
}

// Live is conservative. A status this code does not know counts as running.
func (s SandboxRecord) Live() bool { return s.Status != "destroyed" && s.Status != "failed" }

// Sandboxes lists what this key created since a time, newest first. It fails
// rather than return part of the list.
func (s *Sandcovery) Sandboxes(ctx context.Context, since time.Time) ([]SandboxRecord, error) {
	var all []SandboxRecord
	cursor := ""
	for range maxPages {
		page, next, err := s.page(ctx, cursor)
		if err != nil {
			return nil, err
		}
		for _, record := range page {
			if record.ID == "" || record.Status == "" || record.CreatedAt.IsZero() {
				return nil, errors.New("impact: incomplete sandbox record")
			}
			if record.CreatedAt.Before(since) {
				return all, nil
			}
			all = append(all, record)
		}
		if next == "" {
			return all, nil
		}
		cursor = next
	}
	return nil, errors.New("impact: sandbox list is too long")
}

func (s *Sandcovery) page(ctx context.Context, cursor string) ([]SandboxRecord, string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	query := url.Values{"limit": {"100"}, "order": {"desc"}}
	if cursor != "" {
		query.Set("cursor", cursor)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.list+"?"+query.Encode(), nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Authorization", "Bearer "+s.key)
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("impact: list sandboxes: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("impact: list sandboxes: HTTP %d", resp.StatusCode)
	}
	const limit = 4 << 20
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, "", fmt.Errorf("impact: list sandboxes: %w", err)
	}
	var body struct {
		Data *[]SandboxRecord `json:"data"`
		Next string           `json:"next_cursor"`
	}
	if len(raw) > limit || json.Unmarshal(raw, &body) != nil || body.Data == nil {
		return nil, "", errors.New("impact: unreadable sandbox list")
	}
	return *body.Data, body.Next, nil
}

// Settled implements settler. Sandcovery records a sandbox before starting it
// and destroys it at its TTL even when the create reply was lost. Once that
// time has passed and the list shows nothing running, the create is closed.
// A live sandbox that Ripple cannot identify is never destroyed, only waited
// for, because another program may own it.
func (s *Sandcovery) Settled(ctx context.Context, ended time.Time) error {
	if time.Since(ended) < sandboxTTL+settleGrace {
		return errors.New("impact: a sandbox may still be within its lifetime")
	}
	records, err := s.Sandboxes(ctx, ended.Add(-maxSandboxLife))
	if err != nil {
		return err
	}
	for _, record := range records {
		if record.Live() {
			return errors.New("impact: the provider still lists a running sandbox")
		}
	}
	return nil
}
