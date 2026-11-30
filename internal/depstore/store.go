package depstore

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/kanthorlabs/sag/internal/secret/awssso"
)

const encExt = ".sso.enc"

type Store struct {
	dir string
	key []byte
}

func New(dir string, key []byte) *Store {
	return &Store{dir: dir, key: key}
}

func validateDep(dep string) error {
	if dep == "" {
		return errors.New("depstore: dep name must not be empty")
	}
	if dep == ".." {
		return errors.New("depstore: dep name must not be ..")
	}
	if strings.ContainsAny(dep, "/\\") {
		return errors.New("depstore: dep name must not contain path separators")
	}
	return nil
}

func (s *Store) path(dep string) string {
	return filepath.Join(s.dir, dep+encExt)
}

func (s *Store) Write(dep string, doc awssso.SSOSecret) error {
	if err := validateDep(dep); err != nil {
		return err
	}
	if err := os.MkdirAll(s.dir, 0700); err != nil {
		return fmt.Errorf("depstore: mkdir %s: %w", s.dir, err)
	}
	plain, err := json.Marshal(doc)
	if err != nil {
		return fmt.Errorf("depstore: marshal: %w", err)
	}
	block, err := aes.NewCipher(s.key)
	if err != nil {
		return fmt.Errorf("depstore: cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return fmt.Errorf("depstore: gcm: %w", err)
	}
	nonce := make([]byte, 12)
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return fmt.Errorf("depstore: nonce: %w", err)
	}
	ct := gcm.Seal(nil, nonce, plain, []byte(dep))
	payload := append(nonce, ct...)

	tmp, err := os.CreateTemp(s.dir, ".tmp-*.sso.enc")
	if err != nil {
		return fmt.Errorf("depstore: temp file: %w", err)
	}
	tmpName := tmp.Name()
	defer func() {
		_ = os.Remove(tmpName)
	}()
	if err := tmp.Chmod(0600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("depstore: chmod temp: %w", err)
	}
	if _, err := tmp.Write(payload); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("depstore: write temp: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("depstore: close temp: %w", err)
	}
	if err := os.Rename(tmpName, s.path(dep)); err != nil {
		return fmt.Errorf("depstore: rename: %w", err)
	}
	return nil
}

func (s *Store) Read(dep string) (awssso.SSOSecret, bool, error) {
	if err := validateDep(dep); err != nil {
		return awssso.SSOSecret{}, false, err
	}
	payload, err := os.ReadFile(s.path(dep))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return awssso.SSOSecret{}, false, nil
		}
		return awssso.SSOSecret{}, false, fmt.Errorf("depstore: read: %w", err)
	}
	block, err := aes.NewCipher(s.key)
	if err != nil {
		return awssso.SSOSecret{}, false, fmt.Errorf("depstore: cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return awssso.SSOSecret{}, false, fmt.Errorf("depstore: gcm: %w", err)
	}
	if len(payload) < 12 {
		return awssso.SSOSecret{}, false, errors.New("depstore: file too short")
	}
	nonce := payload[:12]
	ct := payload[12:]
	plain, err := gcm.Open(nil, nonce, ct, []byte(dep))
	if err != nil {
		return awssso.SSOSecret{}, false, fmt.Errorf("depstore: decrypt: %w", err)
	}
	var doc awssso.SSOSecret
	if err := json.Unmarshal(plain, &doc); err != nil {
		return awssso.SSOSecret{}, false, fmt.Errorf("depstore: unmarshal: %w", err)
	}
	return doc, true, nil
}

func (s *Store) Prune(keep []string) error {
	keepSet := make(map[string]bool, len(keep))
	for _, k := range keep {
		keepSet[k] = true
	}
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("depstore: readdir: %w", err)
	}
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, encExt) {
			continue
		}
		dep := strings.TrimSuffix(name, encExt)
		if keepSet[dep] {
			continue
		}
		if err := os.Remove(filepath.Join(s.dir, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("depstore: remove %s: %w", name, err)
		}
	}
	return nil
}
