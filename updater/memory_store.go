package updater

import (
	"context"
	"maps"
	"slices"
	"strconv"
	"sync"
)

type (
	memoryPendingStore struct {
		records map[string]ImageUpdateRecord
		mu      sync.Mutex
	}
)

// NewMemoryPendingStore returns an in-memory pending update store.
func NewMemoryPendingStore(records ...ImageUpdateRecord) PendingStore {
	byKey := make(map[string]ImageUpdateRecord, len(records))
	for _, record := range records {
		byKey[memoryPendingRecordKey(record)] = record
	}
	return &memoryPendingStore{records: byKey}
}

func (s *memoryPendingStore) PendingImageUpdates(ctx context.Context) ([]ImageUpdateRecord, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	out := make([]ImageUpdateRecord, 0, len(s.records))
	for _, key := range slices.Sorted(maps.Keys(s.records)) {
		out = append(out, s.records[key])
	}
	return out, nil
}

func (s *memoryPendingStore) ClearImageUpdateRecord(ctx context.Context, record ImageUpdateRecord) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	delete(s.records, memoryPendingRecordKey(record))
	return nil
}

func memoryPendingRecordKey(record ImageUpdateRecord) string {
	return strconv.Quote(record.ContainerID) + ":" + strconv.Quote(record.ID) + ":" + strconv.Quote(record.ImageRef())
}
