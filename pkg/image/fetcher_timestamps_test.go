package image

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/client/pkg/jsonmessage"

	"github.com/buildpacks/pack/pkg/logging"
)

const (
	pullStamp = "2019/05/15 01:01:01.000000 "

	// moby writes "ID: " and the status separately; the last status holds two lines in one write.
	plainPull = `{"status":"Preparing","id":"layer1"}
{"status":"Digest: abc\nStatus: done"}`

	// The second progress event redraws the line of the first.
	ttyPull = `{"status":"Fetching","progressDetail":{"current":5},"id":"layer1"}
{"status":"Fetching","progressDetail":{"current":9},"id":"layer1"}
{"status":"Status: done"}`
)

func TestFetchTimestampsNonTTY(t *testing.T) {
	got, _ := renderPull(t, plainPull, false, true)
	t.Logf("actual output: %q", got)

	want := pullStamp + "layer1: Preparing\n" + pullStamp + "Digest: abc\n" + pullStamp + "Status: done\n"
	if got != want {
		t.Errorf("want one timestamp per line\n got: %q\nwant: %q", got, want)
	}
}

func TestFetchTimestampsTTYRedraw(t *testing.T) {
	got, raw := renderPull(t, ttyPull, true, true)
	t.Logf("actual output: %q", got)

	if n := strings.Count(got, pullStamp); n != 3 {
		t.Errorf("want 3 timestamps (two draws and the final status), got %d", n)
	}
	if n := strings.Count(got, "\x1b[1A\x1b[2K\r"+pullStamp+"layer1: Fetching"); n != 2 {
		t.Errorf("want both draws stamped between the carriage return and the ID, got %d", n)
	}
	if !strings.HasSuffix(got, "\x1b[1B"+pullStamp+"Status: done\n") {
		t.Errorf("want the final status stamped once at the start of its line")
	}
	if unstamped := strings.ReplaceAll(got, pullStamp, ""); unstamped != raw {
		t.Errorf("want moby's output intact apart from timestamps\n got: %q\nwant: %q", unstamped, raw)
	}
}

func TestFetchTimestampsDisabled(t *testing.T) {
	for _, isTerm := range []bool{false, true} {
		for _, events := range []string{plainPull, ttyPull} {
			got, raw := renderPull(t, events, isTerm, false)
			t.Logf("actual output (tty=%t): %q", isTerm, got)
			if got != raw {
				t.Errorf("want moby's output unchanged\n got: %q\nwant: %q", got, raw)
			}
		}
	}
}

// renderPull returns events rendered through the writers used by Fetcher.pullImage, and by moby alone.
func renderPull(t *testing.T, events string, isTerm, wantTime bool) (logged, raw string) {
	t.Helper()
	var logBuf, rawBuf bytes.Buffer
	logger := logging.NewLogWithWriters(&logBuf, &logBuf, logging.WithClock(func() time.Time {
		return time.Date(2019, time.May, 15, 1, 1, 1, 0, time.UTC)
	}))
	logger.WantTime(wantTime)
	writer := &colorizedWriter{logging.GetWriterForLevel(logger, logging.InfoLevel)}
	fd := logging.InvalidFileDescriptor
	if err := jsonmessage.DisplayJSONMessagesStream(strings.NewReader(events), writer, fd, isTerm, nil); err != nil {
		t.Fatal(err)
	}
	if err := jsonmessage.DisplayJSONMessagesStream(strings.NewReader(events), &rawBuf, fd, isTerm, nil); err != nil {
		t.Fatal(err)
	}
	return logBuf.String(), rawBuf.String()
}
