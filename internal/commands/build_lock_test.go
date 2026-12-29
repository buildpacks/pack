package commands_test

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/heroku/color"
	"github.com/pkg/errors"
	"github.com/sclevine/spec"
	"github.com/sclevine/spec/report"

	"github.com/buildpacks/pack/internal/commands"
	"github.com/buildpacks/pack/internal/config"
	"github.com/buildpacks/pack/pkg/client"
	"github.com/buildpacks/pack/pkg/logging"
	h "github.com/buildpacks/pack/testhelpers"
)

func TestBuildImageLock(t *testing.T) {
	color.Disable(true)
	defer color.Disable(false)

	spec.Run(t, "BuildImageLock", testBuildImageLock, spec.Random(), spec.Report(report.Terminal{}))
}

func testBuildImageLock(t *testing.T, when spec.G, it spec.S) {
	it.Before(func() {
		t.Setenv("PACK_HOME", t.TempDir())
	})

	when("an image is already being built", func() {
		it("rejects a second build of that image until the first one finishes", func() {
			const (
				imageName = "some/app:v1"
				otherTag  = "some/app:v2"
			)

			var (
				sameImageOut, otherTagOut string
				sameImageErr, otherTagErr error
			)

			packClient := &reentrantBuildClient{}
			packClient.duringFirstBuild = func() error {
				var err error
				if sameImageOut, sameImageErr, err = runBuildCommand(packClient, imageName); err != nil {
					return err
				}
				otherTagOut, otherTagErr, err = runBuildCommand(packClient, otherTag)
				return err
			}

			out, buildErr, err := runBuildCommand(packClient, imageName)
			h.AssertNil(t, err)
			h.AssertNil(t, buildErr)
			h.AssertContains(t, out, "Successfully built image '"+imageName+"'")

			// the overlapping build of the same image fails with a helpful message
			if sameImageErr == nil {
				t.Fatalf("Expected overlapping build of '%s' to fail, but it succeeded with output: %s", imageName, sameImageOut)
			}
			h.AssertContains(t, sameImageOut, imageName)
			h.AssertContainsMatch(t, sameImageOut, `(?i)already (being built|building|in progress)`)

			// the overlapping build of a different tag is unaffected
			h.AssertNil(t, otherTagErr)
			h.AssertContains(t, otherTagOut, "Successfully built image '"+otherTag+"'")

			// the rejected build never reached the client
			h.AssertEq(t, packClient.builtImages, []string{imageName, otherTag})

			// the image can be built again once the first build has finished
			_, buildErr, err = runBuildCommand(packClient, imageName)
			h.AssertNil(t, err)
			h.AssertNil(t, buildErr)
			h.AssertEq(t, packClient.builtImages, []string{imageName, otherTag, imageName})
		})
	})
}

// runBuildCommand executes a new, independent build command and returns its output and its error.
// The last return value is set only when the command does not return in time, e.g. because it waits for
// a lock held by its caller instead of failing fast.
func runBuildCommand(packClient commands.PackClient, imageName string) (string, error, error) {
	const timeout = 10 * time.Second

	var outBuf bytes.Buffer
	command := commands.Build(logging.NewLogWithWriters(&outBuf, &outBuf), config.Config{}, packClient)
	command.SetArgs([]string{"--builder", "my-builder", imageName})

	done := make(chan error, 1)
	go func() { done <- command.Execute() }()

	select {
	case buildErr := <-done:
		return outBuf.String(), buildErr, nil
	case <-time.After(timeout):
		return "", nil, errors.Errorf("build of '%s' did not return within %s", imageName, timeout)
	}
}

// reentrantBuildClient records the images it is asked to build, and runs duringFirstBuild while the first
// build is still in flight. Any PackClient method other than Build panics.
type reentrantBuildClient struct {
	commands.PackClient
	duringFirstBuild func() error
	builtImages      []string
}

func (c *reentrantBuildClient) Build(_ context.Context, opts client.BuildOptions) error {
	c.builtImages = append(c.builtImages, opts.Image)

	// clear the hook before calling it, so that nested builds do not recurse
	hook := c.duringFirstBuild
	c.duringFirstBuild = nil
	if hook == nil {
		return nil
	}
	return hook()
}
