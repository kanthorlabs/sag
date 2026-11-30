package depstore

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kanthorlabs/sag/internal/secret/awssso"
)

func testKey() []byte {
	k := make([]byte, 32)
	for i := range k {
		k[i] = byte(i + 1)
	}
	return k
}

func testDoc() awssso.SSOSecret {
	return awssso.SSOSecret{
		AccessToken:  "tok-access-secret",
		RefreshToken: "tok-refresh-secret",
		ExpiresAt:    "2026-12-01T00:00:00Z",
		AccountId:    "123456789012",
		RoleName:     "ReadOnly",
		Region:       "us-east-1",
		StartUrl:     "https://example.awsapps.com/start",
	}
}

func TestLC_AC3_WriteReadRoundtrip(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "deps")
	s := New(dir, testKey())
	doc := testDoc()

	if err := s.Write("myprofile", doc); err != nil {
		t.Fatalf("Write: %v", err)
	}

	info, err := os.Stat(filepath.Join(dir, "myprofile.sso.enc"))
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if info.Mode()&fs.ModePerm != 0600 {
		t.Fatalf("file mode %o, want 0600", info.Mode()&fs.ModePerm)
	}

	dirInfo, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("stat dir: %v", err)
	}
	if dirInfo.Mode()&fs.ModePerm != 0700 {
		t.Fatalf("dir mode %o, want 0700", dirInfo.Mode()&fs.ModePerm)
	}

	raw, err := os.ReadFile(filepath.Join(dir, "myprofile.sso.enc"))
	if err != nil {
		t.Fatalf("read raw: %v", err)
	}
	if bytes.Contains(raw, []byte(doc.AccessToken)) {
		t.Fatal("raw file contains access token in plain text")
	}
	if bytes.Contains(raw, []byte(doc.RefreshToken)) {
		t.Fatal("raw file contains refresh token in plain text")
	}

	got, found, err := s.Read("myprofile")
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if !found {
		t.Fatal("Read: not found")
	}
	if got.AccessToken != doc.AccessToken || got.ExpiresAt != doc.ExpiresAt {
		t.Fatalf("Read returned wrong doc: %+v", got)
	}
}

func TestLC_AC3_WrongAdditionalDataFails(t *testing.T) {
	dir := t.TempDir()
	s := New(dir, testKey())

	if err := s.Write("myprofile", testDoc()); err != nil {
		t.Fatalf("Write: %v", err)
	}

	src := filepath.Join(dir, "myprofile.sso.enc")
	dst := filepath.Join(dir, "otherprofile.sso.enc")
	raw, err := os.ReadFile(src)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if err := os.WriteFile(dst, raw, 0600); err != nil {
		t.Fatalf("write copy: %v", err)
	}

	_, found, err := s.Read("otherprofile")
	if err == nil {
		t.Fatal("Read with wrong dep name should return an error")
	}
	if found {
		t.Fatal("Read with wrong dep name should return found=false")
	}
}

func TestLC_AC4d_CorruptFileReturnsError(t *testing.T) {
	dir := t.TempDir()
	s := New(dir, testKey())

	corrupt := filepath.Join(dir, "corrupt.sso.enc")
	if err := os.WriteFile(corrupt, []byte("not valid encrypted data at all"), 0600); err != nil {
		t.Fatalf("write corrupt: %v", err)
	}

	_, found, err := s.Read("corrupt")
	if err == nil {
		t.Fatal("Read of corrupt file should return an error")
	}
	if found {
		t.Fatal("Read of corrupt file should return found=false")
	}
}

func TestReadAbsentFile(t *testing.T) {
	dir := t.TempDir()
	s := New(dir, testKey())

	_, found, err := s.Read("nonexistent")
	if err != nil {
		t.Fatalf("Read of absent file should return nil error, got: %v", err)
	}
	if found {
		t.Fatal("Read of absent file should return found=false")
	}
}

func TestLC_AC5_Prune(t *testing.T) {
	dir := t.TempDir()
	s := New(dir, testKey())

	deps := []string{"keep1", "keep2", "delete1"}
	for _, dep := range deps {
		if err := s.Write(dep, testDoc()); err != nil {
			t.Fatalf("Write %s: %v", dep, err)
		}
	}

	other := filepath.Join(dir, "other.txt")
	if err := os.WriteFile(other, []byte("leave me"), 0600); err != nil {
		t.Fatalf("write other: %v", err)
	}

	if err := s.Prune([]string{"keep1", "keep2"}); err != nil {
		t.Fatalf("Prune: %v", err)
	}

	if _, err := os.Stat(filepath.Join(dir, "delete1.sso.enc")); !os.IsNotExist(err) {
		t.Fatal("delete1.sso.enc should have been pruned")
	}
	for _, dep := range []string{"keep1", "keep2"} {
		if _, err := os.Stat(filepath.Join(dir, dep+".sso.enc")); err != nil {
			t.Fatalf("%s.sso.enc should still exist: %v", dep, err)
		}
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatal("other.txt should not be pruned")
	}
}

func TestPruneEmptyDir(t *testing.T) {
	dir := t.TempDir()
	s := New(dir, testKey())
	if err := s.Prune(nil); err != nil {
		t.Fatalf("Prune on empty dir: %v", err)
	}
}

func TestPruneAbsentDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nonexistent")
	s := New(dir, testKey())
	if err := s.Prune(nil); err != nil {
		t.Fatalf("Prune on absent dir: %v", err)
	}
}

func TestValidateDep(t *testing.T) {
	dir := t.TempDir()
	s := New(dir, testKey())

	bad := []string{"", "..", "foo/bar", "foo\\bar"}
	for _, dep := range bad {
		if err := s.Write(dep, testDoc()); err == nil {
			t.Fatalf("Write accepted invalid dep %q", dep)
		}
		if _, _, err := s.Read(dep); err == nil {
			t.Fatalf("Read accepted invalid dep %q", dep)
		}
	}
}

func TestWriteCreatesDir(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "new", "subdir")
	s := New(dir, testKey())

	if err := s.Write("myprofile", testDoc()); err != nil {
		t.Fatalf("Write with new dir: %v", err)
	}

	info, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("stat dir: %v", err)
	}
	if info.Mode()&fs.ModePerm != 0700 {
		t.Fatalf("created dir mode %o, want 0700", info.Mode()&fs.ModePerm)
	}
	_ = strings.Contains("", "")
}
