package docker

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/go-openapi/testify/v2/require"
)

type (
	blockingReadCloser struct {
		readStarted chan struct{}
		closeCalled chan struct{}
	}
)

func TestStreamContainerLogsNonTTYFollowDemultiplexesStdoutAndStderr(t *testing.T) {
	var stream bytes.Buffer
	writeDockerLogFrame(t, &stream, 1, "stdout line\n")
	writeDockerLogFrame(t, &stream, 2, "stderr line\n")

	logsChan := make(chan string, 4)

	err := StreamContainerLogs(t.Context(), io.NopCloser(bytes.NewReader(stream.Bytes())), logsChan, LogOptions{})
	require.NoError(t, err)

	require.ElementsMatch(t, []string{"stdout line", "[STDERR] stderr line"}, drainLogLines(logsChan))
}

func TestStreamContainerLogsTTYFollowStreamsRawOutput(t *testing.T) {
	logsChan := make(chan string, 4)

	err := StreamContainerLogs(t.Context(), io.NopCloser(strings.NewReader("first line\nsecond line")), logsChan, LogOptions{TTY: true})
	require.NoError(t, err)

	require.Equal(t, []string{"first line", "second line"}, drainLogLines(logsChan))
}

func TestStreamContainerLogsNonTTYSnapshotDemultiplexesStdoutAndStderr(t *testing.T) {
	var stream bytes.Buffer
	writeDockerLogFrame(t, &stream, 1, "stdout snapshot\n")
	writeDockerLogFrame(t, &stream, 2, "stderr snapshot\n")

	logsChan := make(chan string, 4)

	err := StreamContainerLogs(t.Context(), io.NopCloser(bytes.NewReader(stream.Bytes())), logsChan, LogOptions{})
	require.NoError(t, err)

	require.ElementsMatch(t, []string{"stdout snapshot", "[STDERR] stderr snapshot"}, drainLogLines(logsChan))
}

func TestStreamContainerLogsTTYSnapshotStreamsRawOutput(t *testing.T) {
	logsChan := make(chan string, 4)

	err := StreamContainerLogs(t.Context(), io.NopCloser(strings.NewReader("snapshot line\ntrailing line")), logsChan, LogOptions{TTY: true})
	require.NoError(t, err)

	require.Equal(t, []string{"snapshot line", "trailing line"}, drainLogLines(logsChan))
}

func TestStreamContainerLogsTTYHandlesLongLinesAndPartialEOF(t *testing.T) {
	longLine := strings.Repeat("a", 70*1024)
	logsChan := make(chan string, 4)

	err := StreamContainerLogs(t.Context(), io.NopCloser(strings.NewReader(longLine+"\npartial tail")), logsChan, LogOptions{TTY: true})
	require.NoError(t, err)

	require.Equal(t, []string{longLine, "partial tail"}, drainLogLines(logsChan))
}

func TestReadLogLinesSplitsUnterminatedOutput(t *testing.T) {
	logsChan := make(chan string, 4)

	err := ReadLogLines(t.Context(), strings.NewReader(strings.Repeat("a", 2*maxLogLineBytes+10)+"\nnext"), logsChan, "")
	require.NoError(t, err)

	lines := drainLogLines(logsChan)
	require.Len(t, lines, 4)
	require.Len(t, lines[0], maxLogLineBytes)
	require.Len(t, lines[1], maxLogLineBytes)
	require.Equal(t, strings.Repeat("a", 10), lines[2])
	require.Equal(t, "next", lines[3])
}

func TestStreamContainerLogsTTYPythonLikeFollowDoesNotReturnEmptyLogs(t *testing.T) {
	logsChan := make(chan string, 4)

	err := StreamContainerLogs(
		t.Context(),
		io.NopCloser(strings.NewReader("2026-03-22 10:15:00 - INFO - Starting miner\n2026-03-22 10:15:01 - INFO - Connected")),
		logsChan,
		LogOptions{TTY: true},
	)
	require.NoError(t, err)

	lines := drainLogLines(logsChan)
	require.NotEmpty(t, lines)
	require.Equal(t, []string{
		"2026-03-22 10:15:00 - INFO - Starting miner",
		"2026-03-22 10:15:01 - INFO - Connected",
	}, lines)
}

func TestStreamMultiplexedLogsContextCancelDoesNotDeadlock(t *testing.T) {
	var stream bytes.Buffer
	writeDockerLogFrame(t, &stream, 1, "line 1\n")
	writeDockerLogFrame(t, &stream, 1, "line 2\n")
	writeDockerLogFrame(t, &stream, 1, "line 3\n")

	logsChan := make(chan string, 1)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	done := make(chan error, 1)
	go func() {
		done <- StreamMultiplexedLogs(ctx, io.NopCloser(bytes.NewReader(stream.Bytes())), logsChan)
	}()

	require.Eventually(t, func() bool {
		return len(logsChan) == 1
	}, time.Second, 10*time.Millisecond)

	cancel()

	select {
	case err := <-done:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(time.Second):
		require.FailNow(t, "StreamMultiplexedLogs did not exit after cancellation")
	}
}

func TestStreamMultiplexedLogsStreamsBeforeEOF(t *testing.T) {
	pr, pw := io.Pipe()
	logsChan := make(chan string, 4)
	done := make(chan error, 1)
	go func() {
		done <- StreamMultiplexedLogs(t.Context(), pr, logsChan)
	}()

	var frame bytes.Buffer
	writeDockerLogFrame(t, &frame, 2, "early stderr\n")
	_, err := pw.Write(frame.Bytes())
	require.NoError(t, err)

	select {
	case line := <-logsChan:
		require.Equal(t, "[STDERR] early stderr", line)
	case <-time.After(time.Second):
		require.FailNow(t, "StreamMultiplexedLogs buffered output until EOF")
	}

	require.NoError(t, pw.Close())
	require.NoError(t, <-done)
}

func TestStreamMultiplexedLogsContextCancelClosesReader(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	reader := &blockingReadCloser{
		readStarted: make(chan struct{}),
		closeCalled: make(chan struct{}),
	}
	done := make(chan error, 1)
	go func() {
		done <- StreamMultiplexedLogs(ctx, reader, make(chan string, 1))
	}()

	<-reader.readStarted
	cancel()

	require.ErrorIs(t, <-done, context.Canceled)
	select {
	case <-reader.closeCalled:
	case <-time.After(time.Second):
		require.FailNow(t, "StreamMultiplexedLogs did not close the reader on cancellation")
	}
}

func drainLogLines(logsChan chan string) []string {
	close(logsChan)

	lines := make([]string, 0, len(logsChan))
	for line := range logsChan {
		lines = append(lines, line)
	}

	return lines
}

func writeDockerLogFrame(t *testing.T, buffer *bytes.Buffer, streamType byte, payload string) {
	t.Helper()

	_, err := buffer.Write(binary.BigEndian.AppendUint32([]byte{streamType, 0, 0, 0}, uint32(len(payload))))
	require.NoError(t, err)
	_, err = buffer.WriteString(payload)
	require.NoError(t, err)
}

func (r *blockingReadCloser) Read(_ []byte) (int, error) {
	select {
	case <-r.readStarted:
	default:
		close(r.readStarted)
	}

	<-r.closeCalled
	return 0, io.EOF
}

func (r *blockingReadCloser) Close() error {
	select {
	case <-r.closeCalled:
	default:
		close(r.closeCalled)
	}
	return nil
}

func TestTTYCancelUnblocksIdleReader(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	reader := &blockingReadCloser{readStarted: make(chan struct{}), closeCalled: make(chan struct{})}
	defer func() { _ = reader.Close() }()
	done := make(chan error, 1)
	go func() { done <- StreamContainerLogs(ctx, reader, make(chan string), LogOptions{TTY: true}) }()
	<-reader.readStarted
	cancel()
	select {
	case err := <-done:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(time.Second):
		t.Fatal("TTY read still blocked after cancellation")
	}
}

func TestDaemonErrorAfterLogOutput(t *testing.T) {
	var stream bytes.Buffer
	writeDockerLogFrame(t, &stream, 1, "before\n")
	writeDockerLogFrame(t, &stream, 3, "oops")
	lines := make(chan string, 1)
	err := StreamMultiplexedLogs(t.Context(), io.NopCloser(&stream), lines)
	require.ErrorContains(t, err, "oops")
	require.Equal(t, []string{"before"}, drainLogLines(lines))
}
