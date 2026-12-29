// Package phone connects the phone bridges to the local live clipboard API.
package phone

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strings"
	"time"
)

const timeout = 8 * time.Second

type Client struct {
	URL    string // loopback URL including the platform path
	Origin string // ignore copies sent by this bridge
}

// The live stream sends a keepalive every 25 seconds. Bound individual
// reads so a stalled daemon cannot leave the bridge subscribed forever.
type daemonConn struct{ net.Conn }

func (c daemonConn) Read(p []byte) (int, error) {
	c.SetReadDeadline(time.Now().Add(45 * time.Second))
	return c.Conn.Read(p)
}

var daemon = &http.Client{
	Transport: &http.Transport{
		ResponseHeaderTimeout: timeout,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			var dialer net.Dialer
			conn, err := dialer.DialContext(ctx, network, address)
			if err != nil {
				return nil, err
			}
			return daemonConn{conn}, nil
		},
	},

	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

type Item struct {
	Kind string
	MIME string
	Text string
	Data []byte
}

func (c Client) desktopCopies(ctx context.Context, scanner *bufio.Scanner, limit int, out chan<- Item) {
	defer close(out)
	for scanner.Scan() {
		line, ok := strings.CutPrefix(scanner.Text(), "data: ")
		if !ok {
			continue
		}
		var item struct {
			Origin string `json:"origin"`
			Kind   string `json:"kind"`
			MIME   string `json:"mime"`
			Text   string `json:"text"`
			Data   string `json:"data"`
		}
		if json.Unmarshal([]byte(line), &item) != nil {
			return
		}
		if item.Origin == c.Origin {
			continue
		}
		outItem := Item{Kind: item.Kind, MIME: item.MIME, Text: item.Text}
		if outItem.Kind == "" {
			outItem.Kind = "text"
		}
		if outItem.Kind == "image" {
			data, err := base64.StdEncoding.DecodeString(item.Data)
			if err != nil || len(data) == 0 || len(data) > limit {
				continue
			}
			outItem.Data = data
		} else if item.Text == "" || len(item.Text) > limit {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case out <- outItem:
		}
	}
}

func (c Client) Push(ctx context.Context, text string) error {
	return c.push(ctx, "text/plain;charset=utf-8", []byte(text))
}

func (c Client) PushImage(ctx context.Context, mime string, data []byte) error {
	return c.push(ctx, mime, data)
}

func (c Client) push(ctx context.Context, contentType string, payload []byte) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL+"/push", strings.NewReader(string(payload)))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", contentType)
	resp, err := daemon.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return errors.New("UClip rejected phone copy")
	}
	return nil
}

// Subscribe returns only new copies. Cancel ctx to close the stream.
func (c Client) Subscribe(ctx context.Context, limit int) (<-chan Item, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.URL+"/stream", nil)
	if err != nil {
		return nil, err
	}
	resp, err := daemon.Do(req)
	if err != nil {
		return nil, errors.New("could not reach the local UClip daemon")
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(nil, 6*limit+4096)
	if resp.StatusCode != 200 || !scanner.Scan() || scanner.Text() != ": connected" {
		resp.Body.Close()
		return nil, errors.New("local UClip daemon did not open a live clipboard stream")
	}
	copies := make(chan Item)
	go func() { defer resp.Body.Close(); c.desktopCopies(ctx, scanner, limit, copies) }()
	return copies, nil
}
