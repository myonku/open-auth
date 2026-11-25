package imageasset

import (
	"bytes"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
)

var (
	ErrType  = errors.New("UNSUPPORTED_IMAGE_TYPE")
	ErrSize  = errors.New("IMAGE_TOO_LARGE")
	ErrImage = errors.New("INVALID_IMAGE")
	ErrBusy  = errors.New("IMAGE_PROCESSING_BUSY")
)

type Limits struct{ Bytes, Side, Pixels int }

var (
	Logo   = Limits{256 * 1024, 1024, 1024 * 1024}
	Avatar = Limits{1024 * 1024, 4096, 16000000}
	slots  = make(chan struct{}, 2)
)

type Image struct {
	MediaType string `bson:"media_type"`
	Bytes     []byte `bson:"image_bytes"`
	Width     int    `bson:"width"`
	Height    int    `bson:"height"`
}

func Normalize(data []byte, media string, limits Limits) (Image, error) {
	if len(data) > limits.Bytes {
		return Image{}, ErrSize
	}
	if media != "image/jpeg" && media != "image/png" {
		return Image{}, ErrType
	}
	info, format, err := image.DecodeConfig(bytes.NewReader(data))
	if errors.Is(err, image.ErrFormat) || err == nil && "image/"+format != media {
		return Image{}, ErrType
	}
	if err != nil || info.Width < 1 || info.Height < 1 || info.Width > limits.Side || info.Height > limits.Side || info.Width*info.Height > limits.Pixels {
		return Image{}, ErrImage
	}
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	default:
		return Image{}, ErrBusy
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil || img.Bounds().Dx() != info.Width || img.Bounds().Dy() != info.Height {
		return Image{}, ErrImage
	}
	buf := imageBuffer{limit: limits.Bytes}
	if format == "jpeg" {
		err = jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85})
	} else {
		err = png.Encode(&buf, img)
	}
	if err != nil {
		return Image{}, err
	}
	return Image{MediaType: media, Bytes: buf.Bytes(), Width: info.Width, Height: info.Height}, nil
}

type imageBuffer struct {
	bytes.Buffer
	limit int
}

func (b *imageBuffer) Write(p []byte) (int, error) {
	if len(p) > b.limit-b.Len() {
		return 0, ErrSize
	}
	return b.Buffer.Write(p)
}
