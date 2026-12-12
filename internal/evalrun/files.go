package evalrun

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

func readFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, MaxBytes+1))
}

// RunDir owns results.json in an isolated staging directory. A failed rerun
// must never leave a previous successful result available for collection.
func RunDir(dir string) error {
	dest := filepath.Join(dir, ResultsFile)
	if err := os.Remove(dest); err != nil && !os.IsNotExist(err) {
		return err
	}
	inputs := Inputs{}
	for _, name := range InputNames() {
		data, err := readFile(filepath.Join(dir, name))
		if err != nil {
			return err
		}
		inputs[name] = data
	}
	report, err := Run(inputs)
	if err != nil {
		return err
	}
	data, err := json.Marshal(report)
	if err != nil {
		return err
	}
	if len(data) > MaxBytes {
		return fmt.Errorf("report exceeds %d bytes", MaxBytes)
	}
	tmp, err := os.CreateTemp(dir, ".results-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp.Name(), dest)
}
