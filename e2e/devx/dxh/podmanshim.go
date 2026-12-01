package dxh

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

func BuildPodmanShim(root, dir string) error {
	out := filepath.Join(dir, "podmanshim")
	cmd := exec.Command("go", "build", "-o", out, "./e2e/devx/cmd/podmanshim/")
	cmd.Dir = root
	cmd.Env = os.Environ()
	data, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("go build podmanshim: %w\n%s", err, data)
	}
	link := filepath.Join(dir, "podman")
	_ = os.Remove(link)
	if err := os.Symlink(out, link); err != nil {
		return fmt.Errorf("symlink podman: %w", err)
	}
	return nil
}
