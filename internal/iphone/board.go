package iphone

import (
	"bytes"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/color"
	"image/png"
	"net"
	"slices"
	"time"
	"unicode/utf8"
)

type dict = map[string]any

var textTypes = []string{"public.utf8-plain-text", "public.plain-text", "public.text"}

var imageTypes = []struct{ uti, mime string }{
	{"public.png", "image/png"},
	{"public.jpeg", "image/jpeg"},
	{"com.compuserve.gif", "image/gif"},
	{"org.webmproject.webp", "image/webp"},
	{"public.heic", "image/heic"},
	{"public.tiff", "image/tiff"},
}

func mimeForUTI(uti string) string {
	for _, t := range imageTypes {
		if t.uti == uti {
			return t.mime
		}
	}
	return ""
}

func utiForMIME(mime string) string {
	for _, t := range imageTypes {
		if t.mime == mime {
			return t.uti
		}
	}
	return ""
}

type revision struct {
	nonce string
	count int64
}

type snapshot struct {
	revision
	items []any
}

func (s snapshot) offersText() bool {
	for _, raw := range s.items {
		item, _ := raw.(dict)
		types, _ := item["types"].([]any)
		for _, v := range types {
			if name, ok := v.(string); ok && slices.Contains(textTypes, name) {
				return true
			}
		}
	}
	return false
}

func (s snapshot) text() string {
	for _, raw := range s.items {
		item, _ := raw.(dict)
		data, _ := item["data"].(dict)
		for _, name := range textTypes {
			entry, _ := data[name].(dict)
			b, _ := entry["data"].([]byte)
			if len(b) > 0 && utf8.Valid(b) {
				return string(b)
			}
		}
	}
	return ""
}

func (s snapshot) firstTypeIsImage() bool {
	for _, raw := range s.items {
		item, _ := raw.(dict)
		types, _ := item["types"].([]any)
		if len(types) == 0 {
			continue
		}
		first, _ := types[0].(string)
		return mimeForUTI(first) != "" || first == "com.apple.uikit.image"
	}
	return false
}

func (s snapshot) firstImageUTI() string {
	for _, raw := range s.items {
		item, _ := raw.(dict)
		types, _ := item["types"].([]any)
		for _, t := range imageTypes {
			for _, v := range types {
				if name, _ := v.(string); name == t.uti {
					return t.uti
				}
			}
		}
		return ""
	}
	return ""
}

func (s snapshot) image(limit int) (string, []byte) {
	for _, raw := range s.items {
		item, _ := raw.(dict)
		data, _ := item["data"].(dict)
		for _, t := range imageTypes {
			entry, _ := data[t.uti].(dict)
			b, _ := entry["data"].([]byte)
			if len(b) > 0 {
				return normalizeImage(t.mime, b, limit)
			}
		}
	}
	return "", nil
}

func normalizeImage(mime string, data []byte, limit int) (string, []byte) {
	if mime == "image/png" && (limit <= 0 || len(data) <= limit) {
		return mime, data
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > 40_000_000 {
		return mime, data
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return mime, data
	}
	if mime == "image/jpeg" {
		img = applyOrientation(img, jpegOrientation(data))
	}
	encoded, ok := encodePNGFitting(img, limit)
	if !ok {
		return mime, data
	}
	return "image/png", encoded
}

func encodePNGFitting(img image.Image, limit int) ([]byte, bool) {
	bounds := img.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	for scale := 1.0; scale >= 0.1; scale *= 0.75 {
		scaled := img
		if scale < 1.0 {
			scaled = scaleImage(img, max(1, int(float64(width)*scale)), max(1, int(float64(height)*scale)))
		}
		var buf bytes.Buffer
		encoder := png.Encoder{CompressionLevel: png.BestCompression}
		if encoder.Encode(&buf, scaled) != nil {
			return nil, false
		}
		if limit <= 0 || buf.Len() <= limit {
			return buf.Bytes(), true
		}
	}
	return nil, false
}

func scaleImage(img image.Image, width, height int) image.Image {
	bounds := img.Bounds()
	srcWidth, srcHeight := bounds.Dx(), bounds.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		srcY := bounds.Min.Y + min(srcHeight-1, int((float64(y)+0.5)*float64(srcHeight)/float64(height)))
		for x := 0; x < width; x++ {
			srcX := bounds.Min.X + min(srcWidth-1, int((float64(x)+0.5)*float64(srcWidth)/float64(width)))
			dst.Set(x, y, color.RGBAModel.Convert(img.At(srcX, srcY)))
		}
	}
	return dst
}

func jpegOrientation(data []byte) int {
	if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return 1
	}
	for i := 2; i+4 <= len(data); {
		if data[i] != 0xFF {
			return 1
		}
		marker := data[i+1]
		size := int(data[i+2])<<8 | int(data[i+3])
		if size < 2 || i+2+size > len(data) {
			return 1
		}
		seg := data[i+4 : i+2+size]
		if marker == 0xE1 && len(seg) > 14 && string(seg[:6]) == "Exif\x00\x00" {
			return exifOrientation(seg[6:])
		}
		if marker == 0xDA {
			return 1
		}
		i += 2 + size
	}
	return 1
}

func exifOrientation(tiff []byte) int {
	if len(tiff) < 8 {
		return 1
	}
	var order func([]byte) uint32
	var order16 func([]byte) int
	switch string(tiff[:2]) {
	case "II":
		order = func(b []byte) uint32 { return uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 | uint32(b[3])<<24 }
		order16 = func(b []byte) int { return int(b[0]) | int(b[1])<<8 }
	case "MM":
		order = func(b []byte) uint32 { return uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3]) }
		order16 = func(b []byte) int { return int(b[0])<<8 | int(b[1]) }
	default:
		return 1
	}
	if order(tiff[4:8]) > uint32(len(tiff)) {
		return 1
	}
	off := int(order(tiff[4:8]))
	if off+2 > len(tiff) {
		return 1
	}
	count := order16(tiff[off : off+2])
	for n := 0; n < count; n++ {
		entry := off + 2 + n*12
		if entry+12 > len(tiff) {
			return 1
		}
		if order16(tiff[entry:entry+2]) == 0x0112 {
			v := order16(tiff[entry+8 : entry+10])
			if v >= 1 && v <= 8 {
				return v
			}
			return 1
		}
	}
	return 1
}

func applyOrientation(img image.Image, orientation int) image.Image {
	if orientation <= 1 {
		return img
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	swap := orientation >= 5
	outW, outH := w, h
	if swap {
		outW, outH = h, w
	}
	out := image.NewRGBA(image.Rect(0, 0, outW, outH))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var nx, ny int
			switch orientation {
			case 2:
				nx, ny = w-1-x, y
			case 3:
				nx, ny = w-1-x, h-1-y
			case 4:
				nx, ny = x, h-1-y
			case 5:
				nx, ny = y, x
			case 6:
				nx, ny = h-1-y, x
			case 7:
				nx, ny = h-1-y, w-1-x
			case 8:
				nx, ny = y, w-1-x
			}
			out.Set(nx, ny, img.At(b.Min.X+x, b.Min.Y+y))
		}
	}
	return out
}

func (s snapshot) listsTextAfterRichFormat() bool {
	for _, raw := range s.items {
		item, _ := raw.(dict)
		types, _ := item["types"].([]any)
		if len(types) == 0 {
			continue
		}
		if first, _ := types[0].(string); slices.Contains(textTypes, first) {
			continue
		}
		for _, v := range types[1:] {
			if name, ok := v.(string); ok && slices.Contains(textTypes, name) {
				return true
			}
		}
	}
	return false
}

type requestFunc func(dict) (snapshot, error)

func boardClient(conn net.Conn, client *remoteXPC) requestFunc {
	return boardClientTimeout(conn, client, timeout)
}

func boardClientTimeout(conn net.Conn, client *remoteXPC, limit time.Duration) requestFunc {
	return func(request dict) (snapshot, error) {
		conn.SetDeadline(time.Now().Add(limit))
		response, err := client.request(request)
		if err != nil {
			return snapshot{}, err
		}
		board, _ := response["pasteboard"].(dict)
		metadata, _ := board["metadata"].(dict)
		nonce, ok := metadata["nonce"].(string)
		count, valid := metadata["changeCount"].(int64)
		if !ok || !valid || response["command"] != request["command"].(string)+"_REPLY" {
			return snapshot{}, errors.New("invalid pasteboard reply")
		}
		items, _ := board["items"].([]any)
		return snapshot{revision{nonce, count}, items}, nil
	}
}

func pull(policy string) dict {
	return dict{"command": "PULL", "pasteboardName": "general", "dataPolicy": dict{policy: dict{}}}
}

func setText(text string) dict {
	data := dict{}
	payload := []byte(text)
	for _, name := range textTypes {
		data[name] = dict{"data": payload}
	}
	return dict{"command": "SET", "pasteboardName": "general", "sourceMetadata": nil, "items": []any{dict{"types": textTypes, "data": data}}}
}

func setImage(mime string, payload []byte) dict {
	uti := utiForMIME(mime)
	data := dict{uti: dict{"data": payload}}
	return dict{"command": "SET", "pasteboardName": "general", "sourceMetadata": nil, "items": []any{dict{"types": []string{uti}, "data": data}}}
}
