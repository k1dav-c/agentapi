package agentio

import "github.com/coder/agentapi/lib/native"

// ImageBlocks reads the attached image files as base64 and makes each the
// adapter's content block for it; nil without images.
func ImageBlocks[T any](images []native.Image, block func(data, mediaType string) T) ([]T, error) {
	var out []T
	for _, img := range images {
		data, err := img.Base64()
		if err != nil {
			return nil, err
		}
		out = append(out, block(data, img.MediaType))
	}
	return out, nil
}
