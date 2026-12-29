package commands

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"

	"github.com/google/go-containerregistry/pkg/name"
	"github.com/pkg/errors"

	"github.com/buildpacks/pack/internal/config"
	"github.com/buildpacks/pack/internal/style"
	"github.com/buildpacks/pack/pkg/client"
)

const buildLocksDir = "build-locks"

// errLockHeld is returned by tryLockFile when the lock is held through another open file.
var errLockHeld = errors.New("lock is held")

// lockImageBuild takes the lock for building the given image, failing immediately if another build holds it.
// The operating system drops the lock when the process ends, however it ends. Lock files are never removed:
// unlinking one could let two builds hold locks on different files with the same path.
func lockImageBuild(inputImage client.InputImageReference) (unlock func(), err error) {
	key, err := buildLockKey(inputImage)
	if err != nil {
		return nil, errors.Wrapf(err, "resolving build lock for image %s", style.Symbol(inputImage.Name()))
	}

	file, err := openBuildLockFile(key)
	if err != nil {
		return nil, errors.Wrapf(err, "opening build lock for image %s", style.Symbol(inputImage.Name()))
	}

	if err := tryLockFile(file); err != nil {
		file.Close()
		if errors.Is(err, errLockHeld) {
			return nil, errors.Errorf("image %s is already being built by another pack build; wait for it to finish, then try again", style.Symbol(inputImage.Name()))
		}
		return nil, errors.Wrapf(err, "acquiring build lock for image %s", style.Symbol(inputImage.Name()))
	}

	return func() { file.Close() }, nil
}

// buildLockKey returns the same key for every spelling of the same build output.
func buildLockKey(inputImage client.InputImageReference) (string, error) {
	if inputImage.Layout() {
		path, err := inputImage.FullName()
		if err != nil {
			return "", err
		}
		return "oci:" + resolveExistingPath(path), nil
	}

	ref, err := name.ParseReference(inputImage.Name(), name.WeakValidation)
	if err != nil {
		return "", err
	}
	return ref.Name(), nil
}

// resolveExistingPath resolves symlinks in the part of path that exists, so that the result
// does not change when a build creates the rest of it.
func resolveExistingPath(path string) string {
	rest := ""
	for dir := path; ; dir = filepath.Dir(dir) {
		if resolved, err := filepath.EvalSymlinks(dir); err == nil {
			return filepath.Join(resolved, rest)
		}
		if dir == filepath.Dir(dir) {
			return path
		}
		rest = filepath.Join(filepath.Base(dir), rest)
	}
}

func openBuildLockFile(key string) (*os.File, error) {
	packHome, err := config.PackHome()
	if err != nil {
		return nil, err
	}
	if err := config.MkdirAll(packHome); err != nil {
		return nil, err
	}

	locksDir := filepath.Join(packHome, buildLocksDir)
	if err := os.MkdirAll(locksDir, 0700); err != nil {
		return nil, err
	}

	sum := sha256.Sum256([]byte(key))
	return os.OpenFile(filepath.Join(locksDir, hex.EncodeToString(sum[:])+".lock"), os.O_CREATE|os.O_RDWR, 0600)
}
