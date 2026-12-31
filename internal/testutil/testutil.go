// Package testutil provides shared helpers for analyzer tests.
package testutil

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

var (
	downloadOnce sync.Once
	downloadErr  error
)

// TestData returns the absolute path to the repository's standalone testdata
// module and ensures its dependencies are present in the local module cache
// (required because analysistest runs module-mode loads with GOPROXY=off).
func TestData(t testing.TB) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	dir := filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", "testdata"))
	downloadOnce.Do(func() {
		downloadErr = ensureModuleDeps(dir)
	})
	if downloadErr != nil {
		t.Fatalf("download testdata module deps: %v", downloadErr)
	}
	return dir
}

func ensureModuleDeps(dir string) error {
	// Fast path: check if mygo is already present in GOMODCACHE.
	if ver := requiredVersion(filepath.Join(dir, "go.mod"), "github.com/egoist/mygo"); ver != "" {
		if cache := goModCache(); cache != "" {
			if st, err := os.Stat(filepath.Join(cache, "github.com", "egoist", "mygo@"+ver)); err == nil && st.IsDir() {
				return nil
			}
		}
	}
	cmd := exec.Command("go", "mod", "download")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		return &downloadError{err: err, out: string(out)}
	}
	return nil
}

type downloadError struct {
	err error
	out string
}

func (e *downloadError) Error() string {
	if s := strings.TrimSpace(e.out); s != "" {
		return e.err.Error() + ": " + s
	}
	return e.err.Error()
}

func goModCache() string {
	if v := os.Getenv("GOMODCACHE"); v != "" {
		return v
	}
	if out, err := exec.Command("go", "env", "GOMODCACHE").Output(); err == nil {
		return strings.TrimSpace(string(out))
	}
	return ""
}

func requiredVersion(goModPath, modPath string) string {
	data, err := os.ReadFile(goModPath)
	if err != nil {
		return ""
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		fields := strings.Fields(strings.TrimPrefix(strings.TrimSpace(line), "require "))
		if len(fields) >= 2 && fields[0] == modPath {
			return fields[1]
		}
	}
	return ""
}
