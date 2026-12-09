package imagecodec

import (
	"bytes"
	"errors"
	"image"
	"image/jpeg"
	"io"

	"foliospace-reader/internal/imagecodec/jpegcompat"
)

var jpegCompatibilitySlots = make(chan struct{}, 1)

const ErrJPEGCompatibilityDimensions = jpegcompat.ErrDimensions

type Config struct {
	image.Config
	Format                string
	UsesJPEGCompatibility bool
}

// Inspect uses the standard decoder first and retries JPEG headers only for
// the sampling-ratio error. Streaming callers should bound the header input.
func Inspect(reader io.Reader) (Config, error) {
	if source, ok := reader.(*bytes.Reader); ok {
		original := *source
		config, format, err := image.DecodeConfig(source)
		if isUnsupportedJPEGSampling(err) {
			return inspectCompatibilityJPEG(&original)
		}
		return Config{Config: config, Format: format}, err
	}

	var prefix bytes.Buffer
	config, format, err := image.DecodeConfig(io.TeeReader(reader, &prefix))
	if isUnsupportedJPEGSampling(err) {
		return inspectCompatibilityJPEG(io.MultiReader(&prefix, reader))
	}
	return Config{Config: config, Format: format}, err
}

func isUnsupportedJPEGSampling(err error) bool {
	return errors.Is(err, jpeg.UnsupportedError("luma/chroma subsampling ratio"))
}

func inspectCompatibilityJPEG(reader io.Reader) (Config, error) {
	config, err := jpegcompat.DecodeConfig(reader)
	return Config{Config: config, Format: "jpeg", UsesJPEGCompatibility: err == nil}, err
}

// Decode decodes the same source described by Inspect using the selected path.
// The fallback checks its own bounds before allocating pixel storage.
func (config Config) Decode(reader io.Reader) (image.Image, string, error) {
	if !config.UsesJPEGCompatibility {
		return image.Decode(reader)
	}
	jpegCompatibilitySlots <- struct{}{}
	defer func() { <-jpegCompatibilitySlots }()
	decoded, err := jpegcompat.Decode(reader)
	return decoded, "jpeg", err
}
