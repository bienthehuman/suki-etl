package feature_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
)

var binaryDir string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "agos-test-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	binaryDir = dir

	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// binary builds the application once, for tests that need a process to kill.
var binary = sync.OnceValues(func() (string, error) {
	path := filepath.Join(binaryDir, "agos")
	build := exec.Command("go", "build", "-o", path, ".")
	build.Dir = filepath.Join("..", "..")
	if output, err := build.CombinedOutput(); err != nil {
		return "", fmt.Errorf("building the application: %w\n%s", err, output)
	}

	return path, nil
})
