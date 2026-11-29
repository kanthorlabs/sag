package podman

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestSGAC16_ShowSecretSingleFile(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("SGAC16: cannot determine test file path")
	}
	root := file
	for {
		parent := filepath.Dir(root)
		if parent == root {
			t.Fatal("SGAC16: go.mod not found")
		}
		root = parent
		if _, err := os.Stat(filepath.Join(root, "go.mod")); err == nil {
			break
		}
	}

	var found []string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			name := d.Name()
			if name == ".git" || name == "vendor" || name == "testdata" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		if strings.HasSuffix(path, "_test.go") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.Contains(string(data), "--showsecret") {
			rel, _ := filepath.Rel(root, path)
			found = append(found, rel)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("SGAC16: walk: %v", err)
	}
	if len(found) != 1 {
		t.Errorf("SGAC16: --showsecret appears in %d non-test files; want exactly 1; files: %v", len(found), found)
	}
}
