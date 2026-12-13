package impact

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"sync"
	"time"

	"github.com/nrynss/keel/sandbox"
	"github.com/nrynss/ripple/internal/evalrun"
)

// ReplayProvider is an explicitly offline sandbox fixture. It interprets
// staged JSON with the linked evaluator. It never executes uploaded code.
// A replay is not evidence of execution by the staged binary or a live provider.
type ReplayProvider struct {
	mu    sync.Mutex
	files map[string]map[string][]byte
}

func (p *ReplayProvider) Create(ctx context.Context, spec sandbox.CreateSpec) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if spec.TTL <= 0 {
		return "", sandbox.ErrInvalid
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.files == nil {
		p.files = map[string]map[string][]byte{}
	}
	id := "replay-" + rand.Text()
	p.files[id] = map[string][]byte{}
	return id, nil
}

// Settled implements settler. Create returns an ID or allocates nothing, and
// nothing outlives the process, so a run without an ID left nothing behind.
func (p *ReplayProvider) Settled(context.Context, time.Time) error { return nil }

func (p *ReplayProvider) Inspect(_ context.Context, id string) (bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.files[id] == nil {
		return false, sandbox.ErrNotFound
	}
	return true, nil
}
func (p *ReplayProvider) Put(ctx context.Context, id, path string, body io.Reader, executable bool) error {
	if (path == EvaluatorFile) != executable || (!executable && !slices.Contains(evalrun.InputNames(), path)) {
		return sandbox.ErrInvalid
	}
	data, err := io.ReadAll(io.LimitReader(body, evalrun.MaxBytes+1))
	if err != nil {
		return err
	}
	if len(data) > evalrun.MaxBytes {
		return sandbox.ErrTooLarge
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.files[id] == nil {
		return sandbox.ErrNotFound
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	p.files[id][path] = data
	return nil
}
func (p *ReplayProvider) Exec(ctx context.Context, id string, req sandbox.ExecRequest, stdout, stderr io.Writer) (int, error) {
	if !slices.Equal(req.Argv, []string{"./ripple-eval", "run"}) || req.Dir != "" {
		return 0, sandbox.ErrInvalid
	}
	p.mu.Lock()
	inputs := evalrun.Inputs{}
	for _, name := range evalrun.InputNames() {
		inputs[name] = p.files[id][name]
	}
	binary := p.files[id][EvaluatorFile]
	p.mu.Unlock()
	if len(binary) == 0 {
		return 0, sandbox.ErrNotFound
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	report, err := evalrun.Run(inputs)
	if err != nil {
		return 1, nil
	}
	encoded, err := json.Marshal(report)
	if err != nil {
		return 0, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.files[id] == nil {
		return 0, sandbox.ErrNotFound
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	p.files[id][evalrun.ResultsFile] = encoded
	return 0, nil
}
func (p *ReplayProvider) Get(_ context.Context, id, path string) (io.ReadCloser, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if path != evalrun.ResultsFile {
		return nil, errors.New("replay: only results available")
	}
	data := p.files[id][path]
	if data == nil {
		return nil, sandbox.ErrNotFound
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}
func (p *ReplayProvider) Destroy(ctx context.Context, id string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if p.files[id] == nil {
		return sandbox.ErrNotFound
	}
	delete(p.files, id)
	return nil
}
