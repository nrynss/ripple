package scheme

import (
	"bytes"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nrynss/ripple"
	"github.com/nrynss/ripple/internal/documents"
	"github.com/nrynss/ripple/internal/monitor"
	"github.com/nrynss/ripple/internal/policy"
)

const root = "schemes/pmjay/scheme.json"

// bundle copies the embedded PM-JAY files so that a test can change them.
func bundle(t *testing.T) fstest.MapFS {
	t.Helper()
	files := fstest.MapFS{}
	if err := fs.WalkDir(ripple.Replay, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(ripple.Replay, path)
		files[path] = &fstest.MapFile{Data: data}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return files
}

func replace(files fstest.MapFS, path, from, to string) {
	files[path] = &fstest.MapFile{Data: bytes.Replace(files[path].Data, []byte(from), []byte(to), 1)}
}

func TestBuiltin(t *testing.T) {
	r, err := Builtin()
	if err != nil {
		t.Fatal(err)
	}
	s, err := r.Get(PMJAY)
	if err != nil {
		t.Fatal(err)
	}
	if s.EvaluationDate != "2024-10-29" || s.Name != "AB PM-JAY" || s.Templates.Language != "ml" {
		t.Fatalf("%s %s %s", s.EvaluationDate, s.Name, s.Templates.Language)
	}
	recorded, err := s.Recording()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Instructions().Recorded[documents.Digest(recorded.Source)]; !ok {
		t.Fatal("the recorded release has no date")
	}
	for _, id := range []string{"", "PMJAY", "ireland"} {
		if _, err := r.Get(id); err == nil {
			t.Errorf("found %q", id)
		}
	}
	if _, err := NewRegistry(s, s); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Error("accepted a duplicate ID:", err)
	}
	if _, err := NewRegistry(Scheme{}); err == nil {
		t.Error("accepted a scheme without an ID")
	}
}

func TestLoadRefusesDamagedBundles(t *testing.T) {
	if _, err := Load(bundle(t), root, nil); err != nil {
		t.Fatal(err)
	}
	for name, damage := range map[string]func(fstest.MapFS){
		"changed suite": func(f fstest.MapFS) {
			replace(f, "internal/evalrun/testdata/tests.json", "1954-10-30", "1954-10-31")
		},
		"changed evidence":  func(f fstest.MapFS) { replace(f, "testdata/policy/evidence.json", "simplified", "certain") },
		"real case":         func(f fstest.MapFS) { replace(f, "testdata/cases/cases.json", "true", "false") },
		"baseline field":    func(f fstest.MapFS) { replace(f, "testdata/rules/old-policy.json", `"date"`, `"string"`) },
		"missing cases":     func(f fstest.MapFS) { delete(f, "testdata/cases/cases.json") },
		"missing template":  func(f fstest.MapFS) { delete(f, "schemes/pmjay/outreach.ml.txt") },
		"bad template":      func(f fstest.MapFS) { replace(f, "schemes/pmjay/outreach.ml.txt", "{{case_id}}", "") },
		"path outside":      func(f fstest.MapFS) { replace(f, root, "testdata/cases/cases.json", "../cases.json") },
		"newer manifest":    func(f fstest.MapFS) { replace(f, root, `"schema": 1`, `"schema": 2`) },
		"late earlier rule": func(f fstest.MapFS) { replace(f, "testdata/rules/old-policy.json", "2024-10-29", "2025-01-01") },
	} {
		files := bundle(t)
		damage(files)
		if _, err := Load(files, root, nil); err == nil {
			t.Error("accepted", name)
		}
	}
}

func TestIrishAdapterPendingRegistration(t *testing.T) {
	baseline := policy.Policy{Version: "baseline"}
	fields := map[string]string{"age_on_date": "integer"}
	a := ireland{}
	instructions := a.Instructions(baseline, fields)
	if instructions.Programme != "Irish GP Visit Card" || instructions.Topic != "expanding free GP visit cards for children in Ireland" {
		t.Fatalf("%+v", instructions)
	}
	if instructions.Baseline.Version != baseline.Version || len(instructions.Fields) != 1 {
		t.Fatalf("passthrough %+v", instructions)
	}
	recorded, ok := instructions.Recorded[irishExcerptSHA256]
	if !ok || recorded.Date != "2023-08-11" || recorded.Location != " — opening announcement, first body paragraph" {
		t.Fatalf("recorded %+v %v", recorded, ok)
	}
	if instructions.Source != monitor.Irish {
		t.Fatalf("Irish instructions source %v", instructions.Source)
	}
	if got := (pmjay{}).Instructions(policy.Policy{}, nil); got.Source != monitor.PIB {
		t.Fatalf("PM-JAY instructions source %v", got.Source)
	}
	if a.Source().Listing() != "https://www.gov.ie/en/department-of-health/" || a.Source() != monitor.Irish {
		t.Fatalf("Irish source %v", a.Source())
	}
	if (pmjay{}).Source() != monitor.PIB || monitor.PIB.Listing() != "https://www.pib.gov.in/allRel.aspx?lang=1&reg=3" {
		t.Fatalf("PIB source %v", (pmjay{}).Source())
	}
	if (Scheme{Adapter: a}).Source() != monitor.Irish || (Scheme{}).Source() != monitor.PIB {
		t.Fatal("scheme source routing")
	}
	source, err := fs.ReadFile(ripple.Replay, irishExcerpt)
	if err != nil || documents.Digest(source) != irishExcerptSHA256 {
		t.Fatalf("pinned excerpt %v %v", documents.Digest(source), err)
	}
	if _, err := a.Recording(ripple.Replay); err == nil || !strings.Contains(err.Error(), "pending") || !strings.Contains(err.Error(), "#67") {
		t.Fatalf("Recording err %v", err)
	}
	r, err := Builtin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Get(Ireland); err == nil {
		t.Fatal("Irish scheme registered before its T9.4 bundle")
	}
	if _, err := r.Get(PMJAY); err != nil {
		t.Fatal(err)
	}
}
