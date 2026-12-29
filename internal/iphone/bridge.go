package iphone

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"time"

	"github.com/narasaka/universal-clipboard/internal/phone"

	"github.com/danielpaulus/go-ios/ios"
)

const changed = "com.apple.pasteboard.notify.changed"
const locked = "com.apple.springboard.lockcomplete"
const origin = "iPhone (CoreDevice)"

var errTextNotReady = errors.New("the iPhone listed text but returned none")

func Run(ctx context.Context, id string, wifi bool, port, limit int) error {
	// A successful mount changes the advertised services. Reopen the
	// tunnel once, including when running without a service manager.
	sync := func(ctx context.Context, request requestFunc, events <-chan struct{}, _ <-chan struct{}) error {
		return syncText(ctx, request, events, fmt.Sprintf("http://127.0.0.1:%d", port), limit)
	}
	err := runBridge(ctx, id, wifi, true, sync)
	if err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(3 * time.Second):
		return runBridge(ctx, id, wifi, false, sync)
	}
}

type syncFunc func(ctx context.Context, request requestFunc, events, locks <-chan struct{}) error

func runBridge(ctx context.Context, id string, wifi, allowMount bool, sync syncFunc) error {
	started := time.Now()
	var proxy net.Conn
	var device ios.DeviceEntry
	for waiting := false; ; waiting = true {
		device, _ = usbPhone(usbDevices(ctx), id)
		if device.Properties.SerialNumber != "" {
			service, err := ios.ConnectToService(device, proxyName)
			if err != nil {
				return errors.New("could not open CoreDevice over USB. Unlock the paired iPhone and check Developer Mode")
			}
			proxy = service.Conn()
			log.Print("Connected via USB.")
			break
		}
		if wifi {
			if c, err := wireless(ctx, id); err == nil {
				proxy = c
				log.Print("Connected via Wi-Fi.")
				break
			}
		}
		if !waiting {
			log.Print("Waiting for the paired iPhone.")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(retryAfter(time.Since(started))):
		}
	}
	defer proxy.Close()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	tun, err := openTunnel(ctx, proxy)
	if err != nil {
		return errors.New("could not open the CoreDevice tunnel")
	}
	ports, err := tun.services(ctx, id)
	if err != nil {
		return errors.New("could not verify services on the paired iPhone")
	}
	if ports.board == 0 {
		if !allowMount {
			return errors.New("pasteboard service unavailable after mounting the Developer Disk Image")
		}
		if ports.image == 0 {
			return errors.New("iPhone image service unavailable. Check Developer Mode")
		}
		return tun.mountImage(ctx, ports)
	}
	if ports.notifications == 0 {
		return errors.New("iPhone notification service unavailable")
	}
	notifications, err := tun.dial(ctx, ports.notifications)
	if err != nil {
		return errors.New("could not connect to iPhone notifications")
	}
	defer notifications.Close()
	notes := ios.NewPlistCodecReadWriter(notifications, notifications)
	if ios.RsdCheckin(notifications) != nil || notes.Write(dict{"Command": "ObserveNotification", "Name": changed}) != nil ||
		notes.Write(dict{"Command": "ObserveNotification", "Name": locked}) != nil {
		return errors.New("could not subscribe to iPhone notifications")
	}
	notifications.SetDeadline(time.Time{})
	conn, err := tun.dial(ctx, ports.board)
	if err != nil {
		return errors.New("could not connect to the iPhone pasteboard")
	}
	defer conn.Close()
	client, err := connectXPC(conn, 3)
	if err != nil {
		return errors.New("could not start the pasteboard service")
	}
	events := make(chan struct{}, 1)
	locks := make(chan struct{}, 1)
	go watchPhone(ctx, notes, events, locks)
	return sync(ctx, boardClient(conn, client), events, locks)
}

func retryAfter(waited time.Duration) time.Duration {
	if waited < 15*time.Second {
		return 300 * time.Millisecond
	}
	return 3 * time.Second
}

func watchPhone(ctx context.Context, notes ios.PlistCodecReadWriter, events, locks chan<- struct{}) {
	defer close(events)
	for ctx.Err() == nil {
		var note struct{ Command, Name string }
		if notes.Read(&note) != nil || note.Command == "ProxyDeath" {
			return
		}
		if note.Name == locked {
			select {
			case locks <- struct{}{}:
			default:
			}
		}
		if note.Name == changed {
			// Changes coalesce on the general pasteboard.
			select {
			case events <- struct{}{}:
			default:
			}
		}
	}
}

// A single loop owns the board. Even if a notification arrives during SET,
// its revision is recorded before the next PULL can run.
func syncText(ctx context.Context, request requestFunc, events <-chan struct{}, url string, limit int) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	initial, err := request(pull("allPromised"))
	if err != nil {
		return errors.New("could not read the iPhone pasteboard revision")
	}
	seen := initial.revision
	client := phone.Client{URL: url + "/v1/ios", Origin: origin}
	copies, err := client.Subscribe(ctx, limit)
	if err != nil {
		return err
	}
	log.Print("Ready for native text copy and paste.")
	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case text, ok := <-copies:
			if !ok {
				return errors.New("UClip stream closed")
			}
			result, err := request(setText(text))
			if err != nil {
				return errors.New("could not write the iPhone pasteboard")
			}
			seen = result.revision
			continue
		case _, ok := <-events:
			if !ok {
				return errors.New("iPhone notifications stopped")
			}
		case <-ticker.C: // Also detect a silently broken Wi-Fi connection.
		}
		latest, text, err := newText(request, seen)
		if err != nil && !errors.Is(err, errTextNotReady) {
			return err
		}
		seen = latest
		if err := pushText(ctx, client, text, limit); err != nil {
			return err
		}
	}
}

func newText(request requestFunc, seen revision) (revision, string, error) {
	info, err := request(pull("allPromised"))
	if err != nil {
		return seen, "", errors.New("could not check the iPhone pasteboard")
	}
	if info.revision == seen || !info.offersText() {
		return info.revision, "", nil
	}
	// Resolving secondary rich representations can stall Notes for a minute.
	data, err := request(pull("promiseSecondary"))
	if err != nil {
		return seen, "", errors.New("could not read the iPhone pasteboard")
	}
	text := data.text()
	if text == "" && data.listsTextAfterRichFormat() {
		data, err = request(pull("allResolved"))
		if err != nil {
			return seen, "", errors.New("could not read the iPhone pasteboard text")
		}
		text = data.text()
	}
	if text == "" {
		return data.revision, "", errTextNotReady
	}
	return data.revision, text, nil
}

func pushText(ctx context.Context, client phone.Client, text string, limit int) error {
	if text == "" || len(text) > limit {
		return nil
	}
	if client.Push(ctx, text) != nil {
		return errors.New("could not send phone copy to the local UClip daemon")
	}
	return nil
}
