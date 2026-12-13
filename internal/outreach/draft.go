package outreach

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/nrynss/keel/sqlite"
	"github.com/nrynss/ripple/internal/discovery"
	"github.com/nrynss/ripple/internal/impact"
)

type Draft struct {
	RunID      string `json:"run_id"`
	CaseID     string `json:"case_id"`
	DecisionID string `json:"decision_id"`
	Source     string `json:"source"`
	Language   string `json:"language"`
	English    string `json:"english"`
	Text       string `json:"text"`
	Digest     string `json:"digest"`
	ApprovedBy string `json:"approved_by,omitempty"`
	ApprovedAt string `json:"approved_at,omitempty"`
}

func (d Draft) digest() string {
	fields, _ := json.Marshal([]string{d.RunID, d.CaseID, d.DecisionID, d.Source, d.Language, d.English, d.Text})
	return fmt.Sprintf("%x", sha256.Sum256(fields))
}

const replaySource = "demo/translate"

func (t Templates) localBody(caseID string) string {
	return strings.Replace(t.Text[t.Language], caseSlot, caseID, 1)
}

// Recheck the local substitution on approval, including drafts reopened
// after an upgrade. Never contact the translator again to approve a draft.
func (d Draft) current(t Templates) bool {
	return d.Source != "" && d.Source != discovery.ManualTranslation &&
		d.Language == t.Language && d.English == t.Text["en"] && t.Check() == nil &&
		(d.Source != replaySource || d.Text == t.localBody(d.CaseID)) &&
		d.CaseID != "" && strings.Count(d.Text, d.CaseID) == 1 &&
		validTemplate(d.Language, strings.Replace(d.Text, d.CaseID, caseSlot, 1))
}

func Init(ctx context.Context, db *sqlite.DB) error {
	_, err := db.Writer().ExecContext(ctx, `CREATE TABLE IF NOT EXISTS outreach_drafts (
 decision_id TEXT PRIMARY KEY REFERENCES decisions(id),run_id TEXT NOT NULL,case_id TEXT NOT NULL,
 source TEXT NOT NULL,language TEXT NOT NULL,english TEXT NOT NULL,body TEXT NOT NULL,digest TEXT NOT NULL,
 approved_by TEXT,approved_at TEXT)`)
	return err
}

var ErrUnavailable = errors.New("draft unavailable or changed")

// A nil approval creates or reopens the unique draft for a decision. A
// nonnil approval can only authorize a previously stored, matching draft.
type Approval struct{ Digest, Reviewer string }

func Review(ctx context.Context, db *sqlite.DB, t Translator, runID, caseID, decisionID string, approval *Approval) (Draft, error) {
	var created Draft
	if approval == nil {
		var existing bool
		// Preserve approved history across template changes. An unapproved
		// draft made from obsolete wording must be regenerated on open.
		if err := db.Reader().QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM outreach_drafts
 WHERE decision_id=? AND (approved_at IS NOT NULL OR (english=? AND language=? AND (source<>? OR body=?))))`,
			decisionID, t.Templates.Text["en"], t.Templates.Language, replaySource, t.Templates.localBody(caseID)).Scan(&existing); err != nil {
			return Draft{}, err
		}
		if !existing {
			// Never hold a database write lock during discovery or translation.
			e, err := impact.Explain(ctx, db, runID, caseID)
			if err != nil || e.DecisionID != decisionID || e.Held || e.Group != "newly_eligible" {
				return Draft{}, ErrUnavailable
			}
			template, source := t.Translate(ctx)
			created = Draft{RunID: runID, CaseID: caseID, DecisionID: decisionID, Source: source, Language: t.Templates.Language, English: t.Templates.Text["en"], Text: strings.Replace(template, caseSlot, caseID, 1)}
			if !created.current(t.Templates) {
				created.Text, created.Source = "", discovery.ManualTranslation
			}
			created.Digest = created.digest()
		}
	}
	tx, err := db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return Draft{}, err
	}
	defer tx.Rollback()
	if err = impact.CheckOutreach(ctx, tx, runID, caseID, decisionID); err != nil {
		return Draft{}, err
	}
	if created.Digest != "" {
		if _, err = tx.ExecContext(ctx, `INSERT INTO outreach_drafts(decision_id,run_id,case_id,source,language,english,body,digest)
  VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(decision_id) DO UPDATE SET
 source=excluded.source,language=excluded.language,english=excluded.english,body=excluded.body,digest=excluded.digest
 WHERE approved_at IS NULL AND (english<>excluded.english OR language<>excluded.language
  OR (source=? AND body<>excluded.body))`, decisionID, runID, caseID, created.Source, created.Language, created.English, created.Text, created.Digest, replaySource); err != nil {
			return Draft{}, err
		}
	}
	var d Draft
	err = tx.QueryRowContext(ctx, `SELECT decision_id,run_id,case_id,source,language,english,body,digest,coalesce(approved_by,''),coalesce(approved_at,'')
 FROM outreach_drafts WHERE decision_id=? AND run_id=? AND case_id=?`, decisionID, runID, caseID).Scan(&d.DecisionID, &d.RunID, &d.CaseID, &d.Source, &d.Language, &d.English, &d.Text, &d.Digest, &d.ApprovedBy, &d.ApprovedAt)
	if err != nil || d.digest() != d.Digest {
		return Draft{}, ErrUnavailable
	}
	if approval != nil {
		if !d.current(t.Templates) || approval.Digest != d.Digest || approval.Reviewer == "" || d.ApprovedAt != "" {
			return Draft{}, ErrUnavailable
		}
		d.ApprovedBy = approval.Reviewer
		d.ApprovedAt = time.Now().UTC().Format(time.RFC3339Nano)
		if _, err = tx.ExecContext(ctx, "UPDATE outreach_drafts SET approved_by=?,approved_at=? WHERE decision_id=?", d.ApprovedBy, d.ApprovedAt, decisionID); err != nil {
			return Draft{}, err
		}
	}
	return d, tx.Commit()
}
