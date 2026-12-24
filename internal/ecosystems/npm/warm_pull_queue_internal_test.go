package npm

import (
	"strconv"
	"testing"
	"time"

	"github.com/lyonbrown4d/regimux/internal/store/meta"
)

func TestWarmPullQueueBoundsDistinctKeysAndKeepsCounts(t *testing.T) {
	queue := &warmPullQueue{pending: make(map[warmPullKey]meta.ClientPullBatch)}
	first := time.Unix(100, 0)
	last := first.Add(time.Second)
	for index := range maxPendingWarmPullKeys {
		key := warmPullKey{pull: meta.PullKey{Repository: strconv.Itoa(index)}}
		if !queue.submit(key, last) {
			t.Fatalf("submit key %d", index)
		}
	}
	if queue.submit(warmPullKey{pull: meta.PullKey{Repository: "overflow"}}, last) {
		t.Fatal("a new key should use synchronous fallback once the queue is full")
	}
	hot := warmPullKey{pull: meta.PullKey{Repository: "0"}}
	if !queue.submit(hot, first) {
		t.Fatal("an existing key should still accumulate counts")
	}
	batch := queue.takePending()[hot]
	if batch.Count != 2 || !batch.FirstAt.Equal(first) || !batch.LastAt.Equal(last) {
		t.Fatalf("merged batch = %+v", batch)
	}
}
