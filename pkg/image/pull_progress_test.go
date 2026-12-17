package image

import (
	"bytes"
	"strings"
	"testing"

	"github.com/buildpacks/pack/internal/style"
	"github.com/buildpacks/pack/internal/term"
)

func TestDisplayPullProgressInCI(t *testing.T) {
	t.Setenv("CI", "true")
	const messages = `{"id":"abc","status":"Pulling fs layer","progressDetail":{}}
{"id":"abc","status":"Downloading","progressDetail":{"current":1,"total":2}}
{"id":"abc","status":"Pull complete","progressDetail":{}}
{"status":"Status: Downloaded newer image"}`
	var out bytes.Buffer

	// CI may allocate a terminal even though its output is collected as logs.
	if err := displayPullProgress(strings.NewReader(messages), &out, term.InvalidFileDescriptor, true); err != nil {
		t.Fatal(err)
	}

	want := "abc: " + style.Waiting("Pulling fs layer") + "\nabc: " + style.Complete("Pull complete") + "\nStatus: Downloaded newer image\n"
	if got := out.String(); got != want {
		t.Fatalf("unexpected Docker pull output\ngot:  %q\nwant: %q", got, want)
	}
}
