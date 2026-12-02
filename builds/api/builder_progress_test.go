package api

import (
	"bytes"
	"context"
	json "encoding/json/v2"
	"io"
	"strings"
	"testing"
	"time"

	controlapi "github.com/moby/buildkit/api/services/control"
	buildkit "github.com/moby/buildkit/client"
	"github.com/stretchr/testify/assert"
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

func TestRenderDockerBuildStream(t *testing.T) {
	t.Run("decodes buildkit trace, image id, and plain stream lines", func(t *testing.T) {
		traceBytes, err := (&controlapi.StatusResponse{
			Vertexes: []*controlapi.Vertex{
				{
					Digest: "sha256:1111",
					Name:   "RUN echo hello",
				},
			},
			Logs: []*controlapi.VertexLog{
				{
					Vertex: "sha256:1111",
					Stream: 1,
					Msg:    []byte("hello from buildkit\n"),
				},
			},
		}).MarshalVT()
		require.NoError(t, err)

		traceAux, err := json.Marshal(traceBytes)
		require.NoError(t, err)

		stream := strings.Join([]string{
			`{"stream":"Step 1/1\n"}`,
			`{"id":"moby.buildkit.trace","aux":` + string(traceAux) + `}`,
			`{"id":"moby.buildkit.trace","aux":"not-valid-protobuf"}`,
			`{"id":"moby.image.id","aux":{"ID":"sha256:abcdef0123456789"}}`,
		}, "\n") + "\n"

		var out bytes.Buffer
		digest, err := renderDockerBuildStream(t.Context(), strings.NewReader(stream), &out)
		require.NoError(t, err)
		assert.Equal(t, "sha256:abcdef0123456789", digest)
		assert.Contains(t, out.String(), "Step 1/1")
		assert.Contains(t, out.String(), "RUN echo hello")
		assert.Contains(t, out.String(), "hello from buildkit")
	})

	t.Run("returns daemon stream error", func(t *testing.T) {
		var out bytes.Buffer
		_, err := renderDockerBuildStream(t.Context(), strings.NewReader(`{"error":"build exploded","errorDetail":{"message":"build exploded"}}`+"\n"), &out)
		require.ErrorContains(t, err, "build exploded")
	})
}
