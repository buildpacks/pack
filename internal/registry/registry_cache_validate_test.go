package registry

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/heroku/color"

	"github.com/buildpacks/pack/pkg/logging"
	h "github.com/buildpacks/pack/testhelpers"
)

func TestValidateCacheAndDuplicateVersion(t *testing.T) {
	color.Disable(true)
	defer color.Disable(false)

	tmpDir, err := os.MkdirTemp("", "pack-reg-validate-*")
	h.AssertNil(t, err)
	defer os.RemoveAll(tmpDir)

	var outBuf bytes.Buffer
	logger := logging.NewLogWithWriters(&outBuf, &outBuf)

	fixture := h.CreateRegistryFixture(t, tmpDir, filepath.Join("..", "..", "testdata", "registry"))
	cache, err := NewRegistryCache(logger, tmpDir, fixture)
	h.AssertNil(t, err)
	h.AssertNil(t, cache.CreateCache())

	t.Run("valid origin url passes without recreating cache", func(t *testing.T) {
		h.AssertNil(t, cache.validateCache())

		sentinel := filepath.Join(cache.Root, ".sentinel")
		h.AssertNil(t, os.WriteFile(sentinel, []byte("keep"), 0600))
		h.AssertNil(t, cache.Initialize())
		_, err := os.Stat(sentinel)
		h.AssertNil(t, err)
	})

	t.Run("mismatched origin url fails validation", func(t *testing.T) {
		other, err := NewRegistryCache(logger, tmpDir, "https://example.com/other-registry")
		h.AssertNil(t, err)
		other.Root = cache.Root
		err = other.validateCache()
		h.AssertError(t, err, "invalid registry cache remote")
	})

	t.Run("checks origin remote instead of first remote", func(t *testing.T) {
		multiDir := filepath.Join(tmpDir, "multi-remote")
		repo, err := git.PlainInit(multiDir, false)
		h.AssertNil(t, err)
		_, err = repo.CreateRemote(&config.RemoteConfig{
			Name: "alpha",
			URLs: []string{"https://example.com/unrelated"},
		})
		h.AssertNil(t, err)
		_, err = repo.CreateRemote(&config.RemoteConfig{
			Name: "origin",
			URLs: []string{fixture},
		})
		h.AssertNil(t, err)

		multiCache, err := NewRegistryCache(logger, tmpDir, fixture)
		h.AssertNil(t, err)
		multiCache.Root = multiDir
		h.AssertNil(t, multiCache.validateCache())
	})

	t.Run("writeEntry rejects duplicate latest version", func(t *testing.T) {
		bp := Buildpack{
			Namespace: "example",
			Name:      "dup",
			Version:   "1.0.0",
			Address:   "example.com/dup:1.0.0",
		}
		_, err := cache.writeEntry(bp)
		h.AssertNil(t, err)

		_, err = cache.writeEntry(bp)
		h.AssertError(t, err, "same version exists")
	})
}
