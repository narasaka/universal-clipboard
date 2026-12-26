package iphone

import (
	"bytes"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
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

func (s snapshot) image() (string, []byte) {
	for _, raw := range s.items {
		item, _ := raw.(dict)
		data, _ := item["data"].(dict)
		for _, t := range imageTypes {
			entry, _ := data[t.uti].(dict)
			b, _ := entry["data"].([]byte)
			if len(b) > 0 {
				return normalizeImage(t.mime, b)
			}
		}
	}
	return "", nil
}

func normalizeImage(mime string, data []byte) (string, []byte) {
	if mime == "image/png" {
		return mime, data
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return mime, data
	}
	var buf bytes.Buffer
	if png.Encode(&buf, img) != nil {
		return mime, data
	}
	return "image/png", buf.Bytes()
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
