package builder

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/sclevine/spec"
	"github.com/sclevine/spec/report"

	"github.com/buildpacks/pack/pkg/buildpack"
	"github.com/buildpacks/pack/pkg/dist"
	"github.com/buildpacks/pack/pkg/logging"
	h "github.com/buildpacks/pack/testhelpers"
)

type openFailingModule struct{ desc dist.BuildpackDescriptor }

func (m *openFailingModule) Open() (io.ReadCloser, error) { return nil, os.ErrInvalid }
func (m *openFailingModule) Descriptor() buildpack.Descriptor {
	return &m.desc
}

// explodeWorkersRunning reports whether any explodeModules worker goroutine is still alive.
func explodeWorkersRunning() bool {
	buf := make([]byte, 1<<20)
	buf = buf[:runtime.Stack(buf, true)]
	return strings.Contains(string(buf), "builder.explodeModules.func")
}

func TestExplodeModules(t *testing.T) {
	spec.Run(t, "explodeModules", testExplodeModules, spec.Parallel(), spec.Report(report.Terminal{}))
}

func testExplodeModules(t *testing.T, when spec.G, it spec.S) {
	var modules []buildpack.BuildModule

	it.Before(func() {
		modules = make([]buildpack.BuildModule, 5)
		for i := range modules {
			modules[i] = &openFailingModule{desc: dist.BuildpackDescriptor{
				WithInfo: dist.ModuleInfo{ID: "bp", Version: "1"},
			}}
		}
	})

	assertWorkersExit := func() {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for explodeWorkersRunning() {
			if time.Now().After(deadline) {
				t.Fatal("explodeModules worker goroutines are still running (leaked)")
			}
			time.Sleep(10 * time.Millisecond)
		}
	}

	when("a module fails to explode", func() {
		it("returns one error per module and does not leak workers when the temp dir cannot be created", func() {
			// A regular file used as tmpDir makes os.MkdirAll fail for every module.
			tmpDir := filepath.Join(t.TempDir(), "file")
			h.AssertNil(t, os.WriteFile(tmpDir, []byte("x"), 0o600))

			_, errs := explodeModules("buildpack", tmpDir, modules, logging.NewSimpleLogger(io.Discard))
			h.AssertEq(t, len(errs), len(modules))
			assertWorkersExit()
		})

		it("returns one error per module and does not leak workers when the tar cannot be created", func() {
			_, errs := explodeModules("buildpack", t.TempDir(), modules, logging.NewSimpleLogger(io.Discard))
			h.AssertEq(t, len(errs), len(modules))
			assertWorkersExit()
		})
	})
}
