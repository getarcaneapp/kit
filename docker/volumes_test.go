package docker

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-openapi/testify/v2/require"
	mobyVolume "github.com/moby/moby/api/types/volume"
	mobyClient "github.com/moby/moby/client"

	"kit.getarcane.app/cache"
)

func TestVolumeUsageCacheBehavior(t *testing.T) {
	t.Run("deduplicates refresh and honors waiter context", func(t *testing.T) {
		usageCache := NewVolumeUsageCache(VolumeUsageCacheConfig{})

		started := make(chan struct{})
		release := make(chan struct{})
		var startedOnce sync.Once
		var requests atomic.Int32
		dockerClient := newVolumeUsageTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			requests.Add(1)
			startedOnce.Do(func() { close(started) })
			select {
			case <-release:
				writeVolumeUsageResponse(t, w, "shared", 42)
			case <-r.Context().Done():
			}
		})

		firstResult := make(chan error, 1)
		go func() {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			_, err := usageCache.Get(ctx, dockerClient)
			firstResult <- err
		}()

		select {
		case <-started:
		case <-time.After(time.Second):
			require.FailNow(t, "volume usage refresh did not start")
		}

		waiterCtx, waiterCancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
		defer waiterCancel()
		waiterStartedAt := time.Now()
		_, err := usageCache.Get(waiterCtx, dockerClient)
		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.Less(t, time.Since(waiterStartedAt), 250*time.Millisecond)

		close(release)
		require.NoError(t, <-firstResult)
		require.Equal(t, int32(1), requests.Load())
	})

	t.Run("serves stale data while one refresh runs", func(t *testing.T) {
		usageCache := NewVolumeUsageCache(VolumeUsageCacheConfig{})

		secondStarted := make(chan struct{})
		releaseSecond := make(chan struct{})
		var requests atomic.Int32
		dockerClient := newVolumeUsageTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			requestNumber := requests.Add(1)
			if requestNumber == 1 {
				writeVolumeUsageResponse(t, w, "stale", 10)
				return
			}
			if requestNumber == 2 {
				close(secondStarted)
			}
			select {
			case <-releaseSecond:
				writeVolumeUsageResponse(t, w, "fresh", 20)
			case <-r.Context().Done():
			}
		})

		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		_, err := usageCache.Get(ctx, dockerClient)
		require.NoError(t, err)

		key := volumeUsageCacheKey(dockerClient)
		cached, found := usageCache.cache.Peek(key)
		require.True(t, found)
		usageCache.cache.Set(cache.Entry[string, []mobyVolume.Volume]{
			Key:   key,
			Value: cached,
			TTL:   time.Nanosecond,
		})
		time.Sleep(time.Millisecond)

		startedAt := time.Now()
		stale, found := usageCache.GetStaleWhileRevalidate(ctx, dockerClient).Get()
		require.True(t, found)
		require.Len(t, stale, 1)
		require.Equal(t, "stale", stale[0].Name)
		require.Less(t, time.Since(startedAt), 250*time.Millisecond)

		select {
		case <-secondStarted:
		case <-time.After(time.Second):
			require.FailNow(t, "background volume usage refresh did not start")
		}
		_, _ = usageCache.GetStaleWhileRevalidate(ctx, dockerClient).Get()
		require.Equal(t, int32(2), requests.Load())

		close(releaseSecond)
		fresh, err := usageCache.Get(ctx, dockerClient)
		require.NoError(t, err)
		require.Len(t, fresh, 1)
		require.Equal(t, "fresh", fresh[0].Name)
	})

	t.Run("refresh outlives the caller deadline", func(t *testing.T) {
		usageCache := NewVolumeUsageCache(VolumeUsageCacheConfig{})

		release := make(chan struct{})
		dockerClient := newVolumeUsageTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-release:
				writeVolumeUsageResponse(t, w, "slow", 7)
			case <-r.Context().Done():
			}
		})

		callerCtx, callerCancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
		defer callerCancel()
		require.False(t, usageCache.GetStaleWhileRevalidate(callerCtx, dockerClient).IsPresent())

		<-callerCtx.Done()
		close(release)
		require.Eventually(t, func() bool {
			_, found := usageCache.cache.Peek(volumeUsageCacheKey(dockerClient))
			return found
		}, 2*time.Second, 10*time.Millisecond)
	})

	t.Run("isolates and invalidates by daemon host", func(t *testing.T) {
		usageCache := NewVolumeUsageCache(VolumeUsageCacheConfig{})

		clientA := newVolumeUsageTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
			writeVolumeUsageResponse(t, w, "host-a", 1)
		})
		clientB := newVolumeUsageTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
			writeVolumeUsageResponse(t, w, "host-b", 2)
		})

		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		_, err := usageCache.Get(ctx, clientA)
		require.NoError(t, err)
		_, err = usageCache.Get(ctx, clientB)
		require.NoError(t, err)

		cachedA, foundA := usageCache.cache.Peek(volumeUsageCacheKey(clientA))
		cachedB, foundB := usageCache.cache.Peek(volumeUsageCacheKey(clientB))
		require.True(t, foundA)
		require.True(t, foundB)
		require.Equal(t, "host-a", cachedA[0].Name)
		require.Equal(t, "host-b", cachedB[0].Name)

		usageCache.Invalidate(clientA)
		_, foundA = usageCache.cache.Peek(volumeUsageCacheKey(clientA))
		cachedB, foundB = usageCache.cache.Peek(volumeUsageCacheKey(clientB))
		require.False(t, foundA)
		require.True(t, foundB)
		require.Equal(t, "host-b", cachedB[0].Name)
	})
}

func newVolumeUsageTestClient(t *testing.T, handler http.HandlerFunc) *mobyClient.Client {
	t.Helper()

	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	dockerClient, err := mobyClient.New(
		mobyClient.WithHost(server.URL),
		mobyClient.WithAPIVersion("1.55"),
	)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, dockerClient.Close()) })
	return dockerClient
}

func writeVolumeUsageResponse(t *testing.T, w http.ResponseWriter, name string, size int64) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	_, err := fmt.Fprintf(w, `{"VolumeUsage":{"Items":[{"Name":%q,"UsageData":{"Size":%d,"RefCount":1}}]}}`, name, size)
	require.NoError(t, err)
}

func TestVolumeUsageSnapshotsDoNotShareMetadata(t *testing.T) {
	usage := NewVolumeUsageCache(VolumeUsageCacheConfig{})
	client := newVolumeUsageTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"VolumeUsage":{"Items":[{"Name":"db","Labels":{"a":"orig"},"Options":{"b":"orig"},"UsageData":{"Size":10},`+
			`"Status":{"items":[{"c":"orig"}]},"ClusterVolume":{"Info":{"VolumeContext":{"d":"orig"}}}}]}}`)
	})
	first, err := usage.Get(t.Context(), client)
	require.NoError(t, err)
	first[0].Labels["a"] = "changed"
	first[0].Options["b"] = "changed"
	first[0].UsageData.Size = 42
	first[0].Status["items"].([]any)[0].(map[string]any)["c"] = "changed"
	first[0].ClusterVolume.Info.VolumeContext["d"] = "changed"
	second, err := usage.Get(t.Context(), client)
	require.NoError(t, err)
	require.Equal(t, "orig", second[0].Labels["a"])
	require.Equal(t, "orig", second[0].Options["b"])
	require.Equal(t, int64(10), second[0].UsageData.Size)
	require.Equal(t, "orig", second[0].Status["items"].([]any)[0].(map[string]any)["c"])
	require.Equal(t, "orig", second[0].ClusterVolume.Info.VolumeContext["d"])
}
