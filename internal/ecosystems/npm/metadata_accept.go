package npm

import (
	"mime"
	"net/http"
	"strconv"
	"strings"

	"github.com/lyonbrown4d/regimux/pkg/distribution"
)

const installV1MediaType = "application/vnd.npm.install-v1+json"

func metadataAccept(header string) string {
	compactQuality := float64(0)
	fullQuality, fullSpecificity := float64(0), 0
	for value := range strings.SplitSeq(header, ",") {
		media, quality := metadataMediaQuality(value)
		if media == installV1MediaType {
			compactQuality = max(compactQuality, quality)
			continue
		}
		specificity := fullMediaSpecificity(media)
		if specificity > fullSpecificity || specificity == fullSpecificity && quality > fullQuality {
			fullSpecificity, fullQuality = specificity, quality
		}
	}
	if compactQuality > 0 && compactQuality >= fullQuality {
		return installV1MediaType
	}
	return distribution.MediaTypeJSON
}

func metadataMediaQuality(value string) (string, float64) {
	media, params, err := mime.ParseMediaType(value)
	if err != nil {
		return "", 0
	}
	q, ok := params["q"]
	if !ok {
		return media, 1
	}
	quality, err := strconv.ParseFloat(q, 64)
	if err != nil || !(quality >= 0 && quality <= 1) {
		return "", 0
	}
	return media, quality
}

func fullMediaSpecificity(media string) int {
	switch media {
	case distribution.MediaTypeJSON:
		return 3
	case "application/*":
		return 2
	case "*/*":
		return 1
	default:
		return -1
	}
}

func varyOnAccept(headers http.Header) {
	for _, value := range headers.Values("Vary") {
		for field := range strings.SplitSeq(value, ",") {
			field = strings.TrimSpace(field)
			if field == "*" || strings.EqualFold(field, "Accept") {
				return
			}
		}
	}
	headers.Add("Vary", "Accept")
}
