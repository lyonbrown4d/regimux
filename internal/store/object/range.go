package object

import (
	"errors"
	"fmt"
	"strings"

	"github.com/arcgolabs/httpx"
	"github.com/lyonbrown4d/regimux/pkg/distribution"
	"github.com/samber/oops"
)

var errRangeInvalid = errors.New("invalid range")

// HTTPRange represents a single bytes range from an HTTP Range header.
// End is inclusive. For open-ended ranges End is -1. For suffix ranges
// Start is -1 and End contains the suffix length.
type HTTPRange struct {
	Start int64
	End   int64
}

// ParseRange parses an HTTP Range header. Empty headers return nil, nil.
func ParseRange(header string) (*HTTPRange, error) {
	header = strings.TrimSpace(header)
	if header == "" {
		var noRange *HTTPRange
		return noRange, nil
	}

	prefix := distribution.RangeUnitBytes + "="
	if len(header) < len(prefix) || !strings.EqualFold(header[:len(prefix)], prefix) {
		return nil, oops.Wrapf(errRangeInvalid, "only bytes ranges are supported")
	}
	// Preserve the proxy's stricter syntax before delegating numeric parsing.
	spec := header[len(prefix):]
	if strings.ContainsRune(spec, '+') || strings.Count(spec, "-") != 1 {
		return nil, oops.Wrapf(errRangeInvalid, "invalid byte range")
	}
	parsed, err := httpx.ParseByteRange(header)
	if err != nil {
		return nil, oops.Wrapf(errRangeInvalid, "invalid byte range")
	}
	if parsed.Suffix {
		return &HTTPRange{Start: -1, End: parsed.SuffixLength}, nil
	}
	if !parsed.HasEnd {
		return &HTTPRange{Start: parsed.Start, End: -1}, nil
	}
	return &HTTPRange{Start: parsed.Start, End: parsed.End}, nil
}

// IsSuffix reports whether r is a suffix bytes range such as bytes=-500.
func (r HTTPRange) IsSuffix() bool {
	return r.Start < 0 && r.End > 0
}

// IsOpenEnded reports whether r is an open-ended bytes range such as bytes=500-.
func (r HTTPRange) IsOpenEnded() bool {
	return r.Start >= 0 && r.End < 0
}

func (r HTTPRange) String() string {
	switch {
	case r.IsSuffix():
		return fmt.Sprintf("%s=-%d", distribution.RangeUnitBytes, r.End)
	case r.IsOpenEnded():
		return fmt.Sprintf("%s=%d-", distribution.RangeUnitBytes, r.Start)
	default:
		return fmt.Sprintf("%s=%d-%d", distribution.RangeUnitBytes, r.Start, r.End)
	}
}

// Resolve converts suffix/open-ended ranges into an inclusive concrete range.
func (r HTTPRange) Resolve(size int64) (*HTTPRange, error) {
	if size <= 0 {
		return nil, oops.Wrapf(errRangeInvalid, "nonpositive content size")
	}
	var parsed httpx.ByteRange
	switch {
	case r.IsSuffix():
		parsed = httpx.ByteRange{Suffix: true, SuffixLength: r.End}
	case r.IsOpenEnded():
		parsed = httpx.ByteRange{HasStart: true, Start: r.Start}
	case r.Start >= 0 && r.End >= r.Start:
		parsed = httpx.ByteRange{HasStart: true, Start: r.Start, HasEnd: true, End: r.End}
	default:
		return nil, oops.Wrapf(errRangeInvalid, "unsatisfiable range")
	}
	start, end, ok := parsed.Bounds(size)
	if !ok {
		return nil, oops.Wrapf(errRangeInvalid, "start beyond content size")
	}
	return &HTTPRange{Start: start, End: end}, nil
}

// Length returns the inclusive byte length for a concrete range.
func (r HTTPRange) Length() int64 {
	if r.Start < 0 || r.End < r.Start {
		return 0
	}
	return r.End - r.Start + 1
}

// ContentRange returns the HTTP Content-Range header value for a concrete range.
func (r HTTPRange) ContentRange(size int64) string {
	return fmt.Sprintf("%s %d-%d/%d", distribution.RangeUnitBytes, r.Start, r.End, size)
}
