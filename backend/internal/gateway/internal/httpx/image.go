package httpx

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"open-auth/internal/authenticator"
	"open-auth/internal/engine"
	"open-auth/internal/imageasset"
)

func ReadImage(w http.ResponseWriter, r *http.Request, limits imageasset.Limits) (imageasset.Image, error) {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "image/jpeg" && media != "image/png" {
		return imageasset.Image{}, imageasset.ErrType
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, int64(limits.Bytes)))
	var oversized *http.MaxBytesError
	if errors.As(err, &oversized) {
		return imageasset.Image{}, imageasset.ErrSize
	}
	if err != nil {
		return imageasset.Image{}, engine.ErrInput
	}
	return imageasset.Normalize(body, media, limits)
}

func WriteImage(w http.ResponseWriter, img imageasset.Image) {
	w.Header().Set("Content-Type", img.MediaType)
	w.Header().Set("Content-Length", strconv.Itoa(len(img.Bytes)))
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	w.WriteHeader(http.StatusOK)
	w.Write(img.Bytes)
}

func VersionHeader(w http.ResponseWriter, r *http.Request) (uint64, bool) {
	raw := r.Header.Get("If-Match")
	if raw == "" {
		Error(w, http.StatusPreconditionRequired, "PRECONDITION_REQUIRED")
		return 0, false
	}
	if len(raw) < 3 || !strings.HasPrefix(raw, `"`) || !strings.HasSuffix(raw, `"`) || len(r.Header.Values("If-Match")) != 1 {
		BusinessError(w, authenticator.ErrPrecondition)
		return 0, false
	}
	version, err := strconv.ParseUint(raw[1:len(raw)-1], 10, 64)
	if err != nil || raw != ETag(version) {
		BusinessError(w, authenticator.ErrPrecondition)
		return 0, false
	}
	return version, true
}

func ETag(version uint64) string { return `"` + strconv.FormatUint(version, 10) + `"` }
