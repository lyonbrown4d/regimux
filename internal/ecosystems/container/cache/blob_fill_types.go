package cache

import (
	"context"
	"time"

	"github.com/lyonbrown4d/regimux/internal/cache/backend"
	"github.com/lyonbrown4d/regimux/internal/coalescer"
)

type blobFillAttempt struct {
	ctx          context.Context
	req          BlobRequest
	key          string
	fill         *coalescer.Fill
	waitDeadline time.Time
}

type blobFillOwner struct {
	blobFillAttempt
	lease backend.Lease
}
