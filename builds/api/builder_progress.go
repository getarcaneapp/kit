package api

import (
	"context"
	json "encoding/json/v2"
	"errors"
	"io"
	"sync"

	controlapi "github.com/moby/buildkit/api/services/control"
	buildkit "github.com/moby/buildkit/client"
	"github.com/moby/buildkit/util/progress/progressui"
	dockerbuild "github.com/moby/moby/api/types/build"
	"github.com/moby/moby/api/types/jsonstream"
	"github.com/moby/moby/client/pkg/jsonmessage"
)

type (
	// syncWriter serializes writes to a caller-provided writer that is shared
	// between concurrent producers. Callers hand BuildImage a plain io.Writer and
	// must not be required to make it concurrency-safe themselves.
	syncWriter struct {
		w  io.Writer
		mu sync.Mutex
	}
)

func (s *syncWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}

// streamSolveStatus renders BuildKit solve progress exactly as
// `docker buildx build --progress=plain` prints it. It consumes ch until it
// is closed, keeping the solve unblocked even if rendering fails.
//
// ch is bidirectional because progressui's Display.UpdateFrom requires a
// bidirectional channel; this function only receives from it.
func streamSolveStatus(ctx context.Context, ch chan *buildkit.SolveStatus, w io.Writer) error {
	defer func() {
		for range ch {
			// Drain so Solve is never blocked on the status channel after early exit.
		}
	}()

	display, err := progressui.NewDisplay(w, progressui.PlainMode)
	if err != nil {
		return err
	}
	_, err = display.UpdateFrom(ctx, ch)
	return err
}

// renderDockerBuildStream renders a daemon /build response as the raw
// text the docker CLI prints in non-TTY mode. BuildKit trace aux frames are
// decoded into solve statuses and rendered in plain progress mode; everything
// else (classic status/stream lines, errors) renders via jsonmessage.
func renderDockerBuildStream(ctx context.Context, reader io.Reader, w io.Writer) (string, error) {
	// The progress display goroutine and the jsonmessage renderer below write
	// to w concurrently; serialize so callers can pass any plain writer.
	w = &syncWriter{w: w}

	statusCh := make(chan *buildkit.SolveStatus, 16)
	displayDone := make(chan error, 1)
	go func() {
		displayDone <- streamSolveStatus(ctx, statusCh, w)
	}()

	var digest string
	aux := func(msg jsonstream.Message) {
		if msg.Aux == nil {
			return
		}
		switch msg.ID {
		case "moby.image.id":
			var result dockerbuild.Result
			if err := json.Unmarshal(*msg.Aux, &result); err == nil && result.ID != "" {
				digest = result.ID
			}
		case "moby.buildkit.trace":
			var dt []byte
			if err := json.Unmarshal(*msg.Aux, &dt); err != nil {
				return
			}
			var resp controlapi.StatusResponse
			if err := resp.UnmarshalVT(dt); err != nil {
				return
			}
			select {
			case statusCh <- buildkit.NewSolveStatus(&resp):
			case <-ctx.Done():
			}
		}
	}

	err := jsonmessage.DisplayJSONMessagesStream(reader, w, 0, false, aux)
	close(statusCh)
	return digest, errors.Join(err, <-displayDone)
}
