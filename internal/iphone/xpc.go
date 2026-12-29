package iphone

import (
	"bytes"
	"io"
	"net"

	"github.com/danielpaulus/go-ios/ios/xpc"
	"golang.org/x/net/http2"
)

// RemoteXPC opens two HTTP/2 streams. Discovery replies on stream 1 and
// pasteboard replies on stream 3. Only one request is outstanding at a time.
type remoteXPC struct {
	frames           *http2.Framer
	replyStream      uint32
	replyEnded       bool
	nextID           uint64
	connectionWindow int
	windows          map[uint32]int
	initialWindow    int
	pending          bytes.Buffer
}

func connectXPC(conn net.Conn, replyStream uint32) (*remoteXPC, error) {
	if _, err := io.WriteString(conn, http2.ClientPreface); err != nil {
		return nil, err
	}
	f := http2.NewFramer(conn, conn)
	const receiveWindow = 16 << 20
	if err := f.WriteSettings(http2.Setting{ID: http2.SettingMaxConcurrentStreams, Val: 100}, http2.Setting{ID: http2.SettingInitialWindowSize, Val: receiveWindow}); err != nil {
		return nil, err
	}
	if err := f.WriteWindowUpdate(0, receiveWindow-65535); err != nil {
		return nil, err
	}
	x := &remoteXPC{
		frames: f, replyStream: replyStream, nextID: 1,
		connectionWindow: 65535, windows: map[uint32]int{1: 65535, 3: 65535}, initialWindow: 65535,
	}
	// Open the reply channel before terminating the root handshake.
	for _, step := range []struct {
		stream  uint32
		headers bool
		msg     xpc.Message
	}{
		{1, true, xpc.Message{Flags: xpc.AlwaysSetFlag, Body: dict{}}},
		{3, true, xpc.Message{}},
		{1, false, xpc.Message{Flags: 0x201}},
		{3, false, xpc.Message{Flags: xpc.AlwaysSetFlag | xpc.InitHandshakeFlag}},
	} {
		if step.headers {
			if err := f.WriteHeaders(http2.HeadersFrameParam{StreamID: step.stream, EndHeaders: true}); err != nil {
				return nil, err
			}
		}
		if step.msg.Flags != 0 {
			if err := x.send(step.stream, step.msg); err != nil {
				return nil, err
			}
		}
	}
	return x, nil
}

func (x *remoteXPC) request(data dict) (dict, error) {
	msg := xpc.Message{Flags: xpc.AlwaysSetFlag | xpc.DataFlag | xpc.HeartbeatRequestFlag, Id: x.nextID, Body: data}
	x.nextID += 2 // Client message IDs are odd.
	if err := x.send(1, msg); err != nil {
		return nil, err
	}
	return x.receive()
}

func (x *remoteXPC) receive() (dict, error) {
	for {
		msg, err := xpc.DecodeMessage(x)
		if err != nil {
			return nil, err
		}
		if len(msg.Body) > 0 {
			return msg.Body, nil
		}
	}
}

// A text SET includes three representations. Split it at HTTP/2 frame and
// flow-control boundaries, even when the text itself fits in one frame.
func (x *remoteXPC) send(stream uint32, msg xpc.Message) error {
	var data bytes.Buffer
	if err := xpc.EncodeMessage(&data, msg); err != nil {
		return err
	}
	return x.writeData(stream, data.Bytes())
}

func (x *remoteXPC) writeData(stream uint32, data []byte) error {
	for len(data) > 0 {
		n := min(16384, len(data), x.connectionWindow, x.windows[stream])
		if n <= 0 {
			if err := x.readFrame(); err != nil {
				return err
			}
			continue
		}
		if err := x.frames.WriteData(stream, false, data[:n]); err != nil {
			return err
		}
		x.connectionWindow -= n
		data = data[n:]
		x.windows[stream] -= n
	}
	return nil
}

func (x *remoteXPC) Read(p []byte) (int, error) {
	for x.pending.Len() == 0 {
		if err := x.readFrame(); err != nil {
			return 0, err
		}
	}
	return x.pending.Read(p)
}

func (x *remoteXPC) readFrame() error {
	if x.replyEnded {
		return io.EOF
	}
	frame, err := x.frames.ReadFrame()
	if err != nil {
		return err
	}
	switch f := frame.(type) {
	case *http2.HeadersFrame:
		if f.StreamID == x.replyStream && f.StreamEnded() {
			x.replyEnded = true
		}
	case *http2.DataFrame:
		if f.StreamID == x.replyStream {
			x.pending.Write(f.Data())
			x.replyEnded = f.StreamEnded()
		}
		if f.Length > 0 {
			if err := x.frames.WriteWindowUpdate(0, f.Length); err != nil {
				return err
			}
			return x.frames.WriteWindowUpdate(f.StreamID, f.Length)
		}
	case *http2.WindowUpdateFrame:
		if f.StreamID == 0 {
			x.connectionWindow += int(f.Increment)
		}
		if _, ok := x.windows[f.StreamID]; ok {
			x.windows[f.StreamID] += int(f.Increment)
		}
	case *http2.SettingsFrame:
		if !f.IsAck() {
			if size, ok := f.Value(http2.SettingInitialWindowSize); ok {
				for stream := range x.windows {
					x.windows[stream] += int(size) - x.initialWindow
				}
				x.initialWindow = int(size)
			}
			return x.frames.WriteSettingsAck()
		}
	case *http2.PingFrame:
		if !f.IsAck() {
			return x.frames.WritePing(true, f.Data)
		}
	case *http2.RSTStreamFrame:
		// cryptexd may acknowledge a finished upload with STREAM_CLOSED.
		if _, active := x.windows[f.StreamID]; active || (f.ErrCode != http2.ErrCodeStreamClosed && f.ErrCode != http2.ErrCodeNo) {
			return io.ErrUnexpectedEOF
		}
	case *http2.GoAwayFrame:
		return io.ErrUnexpectedEOF
	}
	return nil
}
