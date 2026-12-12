// Package documents keeps immutable public evidence outside operational SQL.
package documents

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

func Digest(body []byte) string { return fmt.Sprintf("%x", sha256.Sum256(body)) }

type Archive string

// Put publishes only completed files, including under concurrent refreshes.
func (a Archive) Put(body []byte) (string, error) {
	digest := Digest(body)
	if err := os.MkdirAll(string(a), 0700); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(string(a), ".incoming-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(body)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return "", err
	}
	if err = os.Link(f.Name(), filepath.Join(string(a), digest)); errors.Is(err, os.ErrExist) {
		_, err = a.Read(digest)
	}
	return digest, err
}

func (a Archive) Read(digest string) ([]byte, error) {
	if len(digest) != 64 || !filepath.IsLocal(digest) || filepath.Base(digest) != digest {
		return nil, errors.New("invalid evidence digest")
	}
	body, err := os.ReadFile(filepath.Join(string(a), digest))
	if err != nil {
		return nil, err
	}
	if Digest(body) != digest {
		return nil, errors.New("corrupt evidence archive")
	}
	return body, nil
}
