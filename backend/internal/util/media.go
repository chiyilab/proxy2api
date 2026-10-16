package util

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
)

const (
	MediaNoSizeLimit int64 = 0
	MaxImageRefBytes       = 20 << 20 // 全站图片上传收口 20MB
	MaxAVRefBytes          = 40 << 20
)

type Media struct {
	Data      []byte
	Kind      string
	MIME      string
	Extension string
}

func DecodeMediaBase64(raw string, maxBytes int64) (Media, error) {
	if raw == "" || strings.IndexAny(raw, " \t\r\n\v\f") >= 0 || looksLikeMediaLocation(raw) {
		return Media{}, errors.New("素材必须是裸 Base64")
	}
	if maxBytes > 0 && int64(base64.StdEncoding.DecodedLen(len(raw))) > maxBytes+2 {
		return Media{}, fmt.Errorf("素材不能超过 %s", formatMediaSize(maxBytes))
	}
	data, err := base64.StdEncoding.Strict().DecodeString(raw)
	if err != nil || len(data) == 0 {
		return Media{}, errors.New("素材 Base64 无效")
	}
	if maxBytes > 0 && int64(len(data)) > maxBytes {
		return Media{}, fmt.Errorf("素材不能超过 %s", formatMediaSize(maxBytes))
	}
	media, ok := detectMedia(data)
	if !ok {
		return Media{}, errors.New("无法识别或不支持的素材格式")
	}
	media.Data = data
	return media, nil
}

func DecodeMediaBase64As(raw, expectedKind string, maxBytes int64) (Media, error) {
	media, err := DecodeMediaBase64(raw, maxBytes)
	if err != nil {
		return Media{}, err
	}
	if media.Kind != expectedKind {
		return Media{}, fmt.Errorf("素材真实类型为 %s，不是 %s", media.Kind, expectedKind)
	}
	return media, nil
}

func looksLikeMediaLocation(raw string) bool {
	lower := strings.ToLower(raw)
	if strings.HasPrefix(lower, "data:") || strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") ||
		strings.HasPrefix(lower, "file://") || strings.HasPrefix(raw, `\\`) || strings.HasPrefix(raw, "./") ||
		strings.HasPrefix(raw, "../") || strings.HasPrefix(raw, "~/") {
		return true
	}
	return len(raw) >= 3 && ((raw[0] >= 'a' && raw[0] <= 'z') || (raw[0] >= 'A' && raw[0] <= 'Z')) && raw[1] == ':' && (raw[2] == '\\' || raw[2] == '/')
}

func detectMedia(data []byte) (Media, bool) {
	switch {
	case len(data) >= 8 && bytes.Equal(data[:8], []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}):
		return Media{Kind: "image", MIME: "image/png", Extension: "png"}, true
	case len(data) >= 3 && bytes.Equal(data[:3], []byte{0xff, 0xd8, 0xff}):
		return Media{Kind: "image", MIME: "image/jpeg", Extension: "jpg"}, true
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return Media{Kind: "image", MIME: "image/webp", Extension: "webp"}, true
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WAVE":
		return Media{Kind: "audio", MIME: "audio/wav", Extension: "wav"}, true
	case isWebM(data):
		return Media{Kind: "video", MIME: "video/webm", Extension: "webm"}, true
	case len(data) >= 12 && string(data[4:8]) == "ftyp":
		return detectISOBaseMedia(data)
	case len(data) >= 3 && string(data[:3]) == "ID3":
		return Media{Kind: "audio", MIME: "audio/mpeg", Extension: "mp3"}, true
	case isMP3Frame(data):
		return Media{Kind: "audio", MIME: "audio/mpeg", Extension: "mp3"}, true
	case isAudioOgg(data):
		return Media{Kind: "audio", MIME: "audio/ogg", Extension: "ogg"}, true
	default:
		return Media{}, false
	}
}

func isWebM(data []byte) bool {
	if len(data) < 4 || !bytes.Equal(data[:4], []byte{0x1a, 0x45, 0xdf, 0xa3}) {
		return false
	}
	probe := data
	if len(probe) > 4096 {
		probe = probe[:4096]
	}
	return bytes.Contains(bytes.ToLower(probe), []byte("webm"))
}

func detectISOBaseMedia(data []byte) (Media, bool) {
	hasVideo := hasBMFFHandler(data, "vide")
	hasAudio := hasBMFFHandler(data, "soun")
	brand := string(data[8:12])
	if hasAudio && !hasVideo || strings.HasPrefix(brand, "M4A") || strings.HasPrefix(brand, "M4B") || strings.HasPrefix(brand, "F4A") {
		return Media{Kind: "audio", MIME: "audio/mp4", Extension: "m4a"}, true
	}
	if brand == "qt  " {
		return Media{Kind: "video", MIME: "video/quicktime", Extension: "mov"}, true
	}
	return Media{Kind: "video", MIME: "video/mp4", Extension: "mp4"}, true
}

func hasBMFFHandler(data []byte, handler string) bool {
	needle := []byte("hdlr")
	for offset := 0; ; {
		i := bytes.Index(data[offset:], needle)
		if i < 0 {
			return false
		}
		i += offset
		if i+16 <= len(data) && string(data[i+12:i+16]) == handler {
			return true
		}
		offset = i + len(needle)
	}
}

func isMP3Frame(data []byte) bool {
	if len(data) < 4 || data[0] != 0xff || data[1]&0xe0 != 0xe0 {
		return false
	}
	version := (data[1] >> 3) & 0x03
	layer := (data[1] >> 1) & 0x03
	bitrate := data[2] >> 4
	sampleRate := (data[2] >> 2) & 0x03
	return version != 0x01 && layer != 0 && bitrate != 0 && bitrate != 0x0f && sampleRate != 0x03
}

func isAudioOgg(data []byte) bool {
	if len(data) < 27 || string(data[:4]) != "OggS" {
		return false
	}
	probe := data
	if len(probe) > 4096 {
		probe = probe[:4096]
	}
	return bytes.Contains(probe, []byte("OpusHead")) || bytes.Contains(probe, []byte("vorbis")) ||
		bytes.Contains(probe, []byte("Speex   ")) || bytes.Contains(probe, []byte("fLaC"))
}

func formatMediaSize(bytes int64) string {
	if bytes%(1<<20) == 0 {
		return fmt.Sprintf("%dMB", bytes/(1<<20))
	}
	return fmt.Sprintf("%d bytes", bytes)
}

// DetectMedia 按魔数识别原始字节的素材类型（不解码 base64）。
func DetectMedia(data []byte) (Media, bool) {
	if len(data) == 0 {
		return Media{}, false
	}
	return detectMedia(data)
}

// MaxRefBytesOfKind 单素材大小上限：图 20MB，视频/音频 40MB。
func MaxRefBytesOfKind(kind string) int64 {
	if kind == "image" {
		return MaxImageRefBytes
	}
	return MaxAVRefBytes
}
