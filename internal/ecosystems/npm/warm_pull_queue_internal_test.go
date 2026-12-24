package npm

import (
	"strconv"
	"testing"
	"time"

	"github.com/lyonbrown4d/regimux/internal/store/meta"
)

func TestWarmPullQueueBoundsDistinctKeysAndKeepsCounts(t *testing.T) {
	queue := &warmPullQueue{pending: make(map[pullTarget]meta.ClientPullBatch)}
	first := time.Unix(100, 0)
	last := first.Add(time.Second)
	for index := range maxPendingWarmPullKeys - 1 {
		key := pullTarget{repository: strconv.Itoa(index), accept: "application/json"}
		if !queue.submit(key, last) {
			t.Fatalf("submit key %d", index)
		}
	}
	full := pullTarget{repository: "0", accept: "application/json"}
	compact := pullTarget{repository: "0", accept: installV1MediaType}
	if !queue.submit(compact, last) {
		t.Fatal("an alternate format of an admitted package should use a distinct slot")
	}
	if queue.submit(pullTarget{repository: "overflow"}, last) {
		t.Fatal("a new key should use synchronous fallback once the queue is full")
	}
	if !queue.submit(full, first) {
		t.Fatal("an existing key should still accumulate counts")
	}
	pending := queue.takePending()
	batch := pending[full]
	if batch.Count != 2 || !batch.FirstAt.Equal(first) || !batch.LastAt.Equal(last) {
		t.Fatalf("merged batch = %+v", batch)
	}
	if got := pending[compact].Count; got != 1 {
		t.Fatalf("compact metadata batch count = %d, want 1", got)
	}
}
