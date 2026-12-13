package history

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"

	"github.com/nrynss/ripple/internal/policy"
)

type Candidate struct {
	Scheme           string          `json:"scheme"`
	Branch           string          `json:"branch"`
	BaseCommit       string          `json:"base_commit"`
	CandidateCommit  string          `json:"candidate_commit"`
	OldPolicy        json.RawMessage `json:"old_policy"`
	NewPolicy        json.RawMessage `json:"new_policy"`
	OldTests         json.RawMessage `json:"old_tests"`
	Tests            json.RawMessage `json:"tests"`
	Changes          []ClauseChange  `json:"changes"`
	StructureChanged bool            `json:"structure_changed"`
}

var (
	schemeName           = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)
	candidateBranch      = regexp.MustCompile(`^candidate/([a-z][a-z0-9_-]{0,63})/([0-9]{4}-[0-9]{2}-[0-9]{2})-([0-9a-f]{64})(?:-[0-9a-f]{12})?$`)
	ErrCandidateConflict = errors.New("history: candidate already exists with different inputs")
	ErrStaleBase         = errors.New("history: approved base moved")
)

// Trust names the reviewed synthetic suite of one scheme by digest. Only that
// suite may enter version control with the scheme's policies, because a
// synthetic flag alone cannot prove provenance. Call it before any proposal:
// a scheme without a trusted suite is always refused. Cases and run reports
// never enter.
func (s *Store) Trust(scheme, suiteSHA256 string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.suites == nil {
		s.suites = map[string]string{}
	}
	s.suites[scheme] = suiteSHA256
}

func (s *Store) trusted(scheme string, tests []byte) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	want, ok := s.suites[scheme]
	return ok && fmt.Sprintf("%x", sha256.Sum256(tests)) == want
}

func canonical(scheme string, p policy.Policy) ([]byte, error) {
	if !schemeName.MatchString(scheme) {
		return nil, errors.New("history: invalid scheme")
	}
	if err := policy.Validate(p); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	if _, err := policy.Parse(raw); err != nil {
		return nil, err
	}
	return raw, nil
}

func head(ctx context.Context, tx *sql.Tx, branch string) (string, error) {
	var hash string
	var dirty bool
	if err := tx.QueryRowContext(ctx, "SELECT hash,dirty FROM dolt_branches WHERE name=?", branch).Scan(&hash, &dirty); err != nil {
		return "", err
	}
	if dirty {
		return "", errors.New("history: branch has uncommitted edits")
	}
	return hash, nil
}

// schemeUnchanged reports whether main's row for one scheme still equals its
// row at base. Another scheme may advance main (seeding or approving its own
// amendment) without touching this scheme's row; that alone must not stale a
// candidate whose own base content is intact. A change to this scheme's row
// since base still stales it. The transaction must be on main.
func schemeUnchanged(ctx context.Context, tx *sql.Tx, scheme, base string) (bool, error) {
	var nowPolicy, nowFixtures, basePolicy, baseFixtures []byte
	if err := tx.QueryRowContext(ctx, "SELECT policy_json,fixtures_json FROM policies WHERE scheme=?", scheme).Scan(&nowPolicy, &nowFixtures); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	if err := tx.QueryRowContext(ctx, "SELECT policy_json,fixtures_json FROM dolt_history_policies WHERE commit_hash=? AND scheme=?", base, scheme).Scan(&basePolicy, &baseFixtures); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	return bytes.Equal(nowPolicy, basePolicy) && bytes.Equal(nowFixtures, baseFixtures), nil
}

// Head returns the approved revision used to bind a proposal.
func (s *Store) Head(ctx context.Context) (string, error) {
	var hash string
	err := s.onMain(ctx, func(tx *sql.Tx) error {
		var err error
		hash, err = head(ctx, tx, "main")
		return err
	})
	return hash, err
}

// Seed installs an established baseline once. It cannot overwrite an
// existing policy or serve as an approval path for later amendments.
func (s *Store) Seed(ctx context.Context, scheme string, baseline policy.Policy) (string, error) {
	raw, err := canonical(scheme, baseline)
	if err != nil {
		return "", err
	}
	var base string
	err = s.onMain(ctx, func(tx *sql.Tx) error {
		var err error
		base, err = head(ctx, tx, "main")
		if err != nil {
			return err
		}
		var existing []byte
		err = tx.QueryRowContext(ctx, "SELECT policy_json FROM policies WHERE scheme=?", scheme).Scan(&existing)
		if err == nil {
			if !bytes.Equal(existing, raw) {
				return errors.New("history: scheme already initialized")
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO policies VALUES (?,?,'[]')", scheme, string(raw)); err != nil {
			return err
		}
		base, err = commit(ctx, tx, "Seed "+scheme)
		return err
	})
	if err != nil {
		return "", err
	}
	return base, nil
}

func cites(p policy.Policy, digest string) bool {
	// The established result is a synthetic assumption. Its digest
	// cannot identify a public amendment.
	for id, e := range p.Evidence {
		if id == "baseline" {
			continue
		}
		if e.SourceSHA256 == digest {
			return true
		}
	}
	return false
}

// Propose accepts the validated public rule and trusted checks only. The
// branch is immutable: repeat ingestion returns the original commit, while
// different content for one source requires explicit reconciliation.
func (s *Store) Propose(ctx context.Context, scheme, base, sourceSHA256 string, p policy.Policy, tests []byte) (Candidate, error) {
	return s.propose(ctx, scheme, base, sourceSHA256, p, tests, false)
}

// Revise proposes another reading of a source beside the first one. Its branch
// is named after the rule's content, so repeating it returns the same commit
// and no earlier candidate changes.
func (s *Store) Revise(ctx context.Context, scheme, base, sourceSHA256 string, p policy.Policy, tests []byte) (Candidate, error) {
	return s.propose(ctx, scheme, base, sourceSHA256, p, tests, true)
}

func (s *Store) propose(ctx context.Context, scheme, base, sourceSHA256 string, p policy.Policy, tests []byte, revise bool) (Candidate, error) {
	raw, err := canonical(scheme, p)
	if err != nil {
		return Candidate{}, err
	}
	if !cites(p, sourceSHA256) || !s.trusted(scheme, tests) {
		return Candidate{}, errors.New("history: missing source or untrusted tests")
	}
	branch := "candidate/" + scheme + "/" + p.EffectiveFrom + "-" + sourceSHA256
	if revise {
		branch += fmt.Sprintf("-%x", sha256.Sum256(raw))[:13]
	}
	var c Candidate
	err = s.onMain(ctx, func(tx *sql.Tx) error {
		_, err := head(ctx, tx, branch)
		if errors.Is(err, sql.ErrNoRows) {
			current, err := head(ctx, tx, "main")
			if err != nil {
				return err
			}
			if current != base {
				unchanged, err := schemeUnchanged(ctx, tx, scheme, base)
				if err != nil {
					return err
				}
				if !unchanged {
					return ErrStaleBase
				}
			}
			if _, err = tx.ExecContext(ctx, "SELECT dolt_branch(?,?)", branch, base); err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, "SELECT dolt_checkout(?)", branch); err != nil {
				return err
			}
			res, err := tx.ExecContext(ctx, "UPDATE policies SET policy_json=?,fixtures_json=? WHERE scheme=?", string(raw), string(tests), scheme)
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			if err != nil {
				return err
			}
			if n != 1 {
				return errors.New("history: missing baseline")
			}
			if _, err = commit(ctx, tx, "Review "+branch); err != nil {
				return err
			}
		} else if err != nil {
			return err
		}
		c, err = s.readCandidate(ctx, tx, branch)
		if err != nil {
			return err
		}
		if c.BaseCommit != base || !bytes.Equal(c.NewPolicy, raw) || !bytes.Equal(c.Tests, tests) {
			return ErrCandidateConflict
		}
		return nil
	})
	if err != nil {
		return Candidate{}, err
	}
	return c, nil
}

func (s *Store) Candidate(ctx context.Context, branch string) (Candidate, error) {
	var c Candidate
	err := s.onMain(ctx, func(tx *sql.Tx) error {
		var err error
		c, err = s.readCandidate(ctx, tx, branch)
		return err
	})
	if err != nil {
		return Candidate{}, err
	}
	return c, nil
}

// Read the actual parent and child snapshots, even after main advances.
func (s *Store) readCandidate(ctx context.Context, tx *sql.Tx, branch string) (Candidate, error) {
	parts := candidateBranch.FindStringSubmatch(branch)
	if parts == nil {
		return Candidate{}, errors.New("history: invalid candidate branch")
	}
	hash, err := head(ctx, tx, branch)
	if err != nil {
		return Candidate{}, err
	}
	c := Candidate{Scheme: parts[1], Branch: branch, CandidateCommit: hash}
	if _, err = tx.ExecContext(ctx, "SELECT dolt_checkout(?)", branch); err != nil {
		return Candidate{}, err
	}
	if err = tx.QueryRowContext(ctx, "SELECT dolt_hashof('HEAD~1')").Scan(&c.BaseCommit); err != nil {
		return Candidate{}, err
	}
	snapshot := func(hash string, raw, tests *json.RawMessage) (policy.Policy, error) {
		var p, f []byte
		if err := tx.QueryRowContext(ctx, "SELECT policy_json,fixtures_json FROM dolt_history_policies WHERE commit_hash=? AND scheme=?", hash, c.Scheme).Scan(&p, &f); err != nil {
			return policy.Policy{}, err
		}
		*raw, *tests = p, f
		return policy.Parse(p)
	}
	old, err := snapshot(c.BaseCommit, &c.OldPolicy, &c.OldTests)
	if err != nil {
		return Candidate{}, err
	}
	next, err := snapshot(hash, &c.NewPolicy, &c.Tests)
	if err != nil {
		return Candidate{}, err
	}
	if next.EffectiveFrom != parts[2] || !cites(next, parts[3]) || !s.trusted(c.Scheme, c.Tests) {
		return Candidate{}, errors.New("history: candidate metadata mismatch")
	}
	if err := checkoutMain(ctx, tx); err != nil {
		return Candidate{}, err
	}
	c.Changes, c.StructureChanged = diff(old, next)
	return c, nil
}
