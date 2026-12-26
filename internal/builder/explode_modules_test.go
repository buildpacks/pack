package builder

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/buildpacks/pack/pkg/buildpack"
	"github.com/buildpacks/pack/pkg/dist"
	"github.com/buildpacks/pack/pkg/logging"
)

type failingModule struct{ desc dist.BuildpackDescriptor }

func (m *failingModule) Open() (io.ReadCloser, error) { return nil, os.ErrInvalid }
func (m *failingModule) Descriptor() buildpack.Descriptor {
	return &m.desc
}

func TestExplodeModulesDoesNotLeakGoroutinesOnError(t *testing.T) {
	dir := t.TempDir()
	// A regular file used as tmpDir makes os.MkdirAll fail for every module.
	tmpDir := filepath.Join(dir, "file")
	if err := os.WriteFile(tmpDir, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	modules := make([]buildpack.BuildModule, 5)
	for i := range modules {
		modules[i] = &failingModule{desc: dist.BuildpackDescriptor{
			WithInfo: dist.ModuleInfo{ID: "bp", Version: "1"},
		}}
	}

	before := runtime.NumGoroutine()
	_, errs := explodeModules("buildpack", tmpDir, modules, logging.NewSimpleLogger(io.Discard))
	if len(errs) != len(modules) {
		t.Fatalf("expected %d errors, got %d", len(modules), len(errs))
	}

	var after int
	for range 50 {
		after = runtime.NumGoroutine()
		if after <= before {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("goroutine leak: before=%d after=%d", before, after)
}
