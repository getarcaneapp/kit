package api

import (
	"context"
	"io"
	"testing"
	"time"

	buildkit "github.com/moby/buildkit/client"
	"github.com/stretchr/testify/require"
)

func TestStreamSolveStatus_DrainsChannelAfterCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	ch := make(chan *buildkit.SolveStatus, 1)
	errCh := make(chan error, 1)

	go func() {
		errCh <- streamSolveStatus(ctx, ch, io.Discard)
	}()

	cancel()

	sent := make(chan struct{})
	go func() {
		for range 32 {
			ch <- &buildkit.SolveStatus{}
		}
		close(ch)
		close(sent)
	}()

	select {
	case <-sent:
	case <-time.After(2 * time.Second):
		t.Fatal("sender blocked on status channel after cancellation")
	}

	require.ErrorIs(t, <-errCh, context.Canceled)
}
