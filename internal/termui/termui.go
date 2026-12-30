package termui

import (
	"archive/tar"
	"bufio"
	"fmt"
	"io"
	"path"
	"path/filepath"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/moby/moby/api/pkg/stdcopy"
	dcontainer "github.com/moby/moby/api/types/container"
	"github.com/rivo/tview"

	"github.com/buildpacks/pack/internal/builder"
	"github.com/buildpacks/pack/internal/container"
	"github.com/buildpacks/pack/pkg/dist"
)

const buildFailed = "[red::b]\n\nBUILD FAILED"

var (
	backgroundColor = tcell.NewRGBColor(5, 30, 40)
)

type app interface {
	SetRoot(root tview.Primitive, fullscreen bool) *tview.Application
	Draw() *tview.Application
	QueueUpdateDraw(f func()) *tview.Application
	Run() error
}

type buildr interface {
	BaseImageName() string
	Buildpacks() []dist.ModuleInfo
	LifecycleDescriptor() builder.LifecycleDescriptor
	Stack() builder.StackMetadata
}

type page interface {
	Handle(txt string)
	Fail(txt string)
	Stop()
	SetNodes(nodes map[string]*tview.TreeNode)
}

type Termui struct {
	app         app
	bldr        buildr
	currentPage page

	appName       string
	runImageName  string
	exitCode      int64
	textChan      chan string
	doneChan      chan struct{} // closed when the UI is closed
	buildpackChan chan dist.ModuleInfo
	nodes         map[string]*tview.TreeNode
}

func NewTermui(appName string, bldr *builder.Builder, runImageName string) *Termui {
	return &Termui{
		appName:       appName,
		bldr:          bldr,
		runImageName:  runImageName,
		app:           tview.NewApplication(),
		buildpackChan: make(chan dist.ModuleInfo, 50),
		textChan:      make(chan string, 50),
		doneChan:      make(chan struct{}),
		nodes:         map[string]*tview.TreeNode{},
	}
}

// Run starts the terminal UI process in the foreground
// and the passed in function in the background.
// If the function failed before the UI was closed, its error is returned.
func (s *Termui) Run(funk func() error) error {
	s.currentPage = NewDetect(s.app, s.buildpackChan, s.bldr)

	buildErr := make(chan error, 1)
	go func() {
		err := funk()
		buildErr <- err
		s.showBuildStatus(err)
	}()
	go s.handle()
	defer s.stop()

	if err := s.app.Run(); err != nil {
		return err
	}

	select {
	case err := <-buildErr:
		return err
	default:
		// the UI was closed before the build finished
		return nil
	}
}

func (s *Termui) stop() {
	close(s.doneChan)
}

// send passes text to the UI, dropping it if the UI was closed
func (s *Termui) send(txt string) {
	select {
	case s.textChan <- txt:
	case <-s.doneChan:
	}
}

func (s *Termui) handle() {
	var detectLogs []string

	for {
		var txt string
		select {
		case txt = <-s.textChan:
		case <-s.doneChan:
			return
		}

		switch {
		// Log lines never contain line breaks, so they can't be mistaken for this status.
		case strings.HasPrefix(txt, buildFailed):
			s.currentPage.Fail(txt)
		// We need a line that signals when detect phase is completed.
		// Since the phase order is: analyze -> detect -> restore -> build -> ...
		// "===> RESTORING" would be the best option. But since restore is optional,
		// "===> BUILDING" serves as the next best option.
		case strings.Contains(txt, "===> BUILDING"):
			s.currentPage.Stop()

			s.currentPage = NewDashboard(s.app, s.appName, s.bldr, s.runImageName, collect(s.buildpackChan), detectLogs)
			s.currentPage.Handle(txt)
		default:
			detectLogs = append(detectLogs, txt)
			s.currentPage.Handle(txt)
		}
	}
}

func (s *Termui) Handler() container.Handler {
	return func(bodyChan <-chan dcontainer.WaitResponse, errChan <-chan error, reader io.Reader) error {
		var (
			r, w    = io.Pipe()
			scanner = bufio.NewScanner(r)
		)
		defer r.Close() // unblocks the copy goroutine on early return

		go func() {
			// a copy error is surfaced by the scanner, a nil error is a regular EOF
			_, err := stdcopy.StdCopy(w, io.Discard, reader)
			w.CloseWithError(err)
		}()

		for {
			select {
			case err := <-errChan:
				return err
			case body := <-bodyChan:
				s.exitCode = body.StatusCode
				if body.StatusCode != 0 {
					return fmt.Errorf("failed with status code: %d", body.StatusCode)
				}
				return nil
			default:
				if scanner.Scan() {
					s.send(scanner.Text())
					continue
				}

				if err := scanner.Err(); err != nil {
					return err
				}
			}
		}
	}
}

func (s *Termui) ReadLayers(reader io.ReadCloser) error {
	defer reader.Close()

	tr := tar.NewReader(reader)

	for {
		header, err := tr.Next()

		switch {
		// if no more files are found return
		case err == io.EOF:
			if s.currentPage != nil {
				s.currentPage.SetNodes(s.nodes)
			}
			return nil

		// return any other error
		case err != nil:
			return err

		// if the header is nil, just skip it (not sure how this happens)
		case header == nil:
			continue

		default:
			name := path.Clean(header.Name)
			dir, base := filepath.Split(name)
			dir = strings.TrimSuffix(dir, "/")

			if s.nodes[dir] == nil {
				s.nodes[dir] = tview.NewTreeNode(dir)
			}

			node := tview.NewTreeNode(base).SetReference(header)
			s.nodes[name] = node
			s.nodes[dir].AddChild(node)
		}
	}
}

func (s *Termui) showBuildStatus(err error) {
	switch {
	case err != nil:
		s.send(buildFailed + "[-:-:-]\n\n" + tview.Escape(err.Error()) + "\n\nPress Ctrl+C to exit")
	case s.exitCode != 0:
		s.send(buildFailed)
	default:
		s.send("[green::b]\n\nBUILD SUCCEEDED")
	}
}

func collect(buildpackChan chan dist.ModuleInfo) []dist.ModuleInfo {
	close(buildpackChan)

	var result []dist.ModuleInfo
	for txt := range buildpackChan {
		result = append(result, txt)
	}

	return result
}
