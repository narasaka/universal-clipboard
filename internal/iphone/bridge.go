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
const origin = "iPhone (CoreDevice)"

func Run(ctx context.Context, id string, wifi bool, port, limit int, images bool) error {
	// A successful mount changes the advertised services. Reopen the
	// tunnel once, including when running without a service manager.
	err := runBridge(ctx, id, wifi, port, limit, images, true)
	if err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(3 * time.Second):
		return runBridge(ctx, id, wifi, port, limit, images, false)
	}
}

func runBridge(ctx context.Context, id string, wifi bool, port, limit int, images, allowMount bool) error {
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
		case <-time.After(3 * time.Second):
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
	if ios.RsdCheckin(notifications) != nil || notes.Write(dict{"Command": "ObserveNotification", "Name": changed}) != nil {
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
	go watchPhone(ctx, notes, events)
	resolve := func() (string, []byte, revision, error) {
		fresh, err := tun.dial(ctx, ports.board)
		if err != nil {
			return "", nil, revision{}, err
		}
		defer fresh.Close()
		freshClient, err := connectXPC(fresh, 3)
		if err != nil {
			return "", nil, revision{}, err
		}
		snap, err := boardClientTimeout(fresh, freshClient, 30*time.Second)(pull("allResolved"))
		if err != nil {
			return "", nil, revision{}, err
		}
		mime, data := snap.image(limit)
		return mime, data, snap.revision, nil
	}
	return syncText(ctx, boardClient(conn, client), resolve, events, fmt.Sprintf("http://127.0.0.1:%d", port), limit, images)
}

func watchPhone(ctx context.Context, notes ios.PlistCodecReadWriter, events chan<- struct{}) {
	defer close(events)
	for ctx.Err() == nil {
		var note struct{ Command, Name string }
		if notes.Read(&note) != nil || note.Command == "ProxyDeath" {
			return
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
type resolveFunc func() (string, []byte, revision, error)

func syncText(ctx context.Context, request requestFunc, resolve resolveFunc, events <-chan struct{}, url string, limit int, images bool) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	initial, err := request(pull("allPromised"))
	if err != nil {
		return errors.New("could not read the iPhone pasteboard revision")
	}
	seen := initial.revision
	var failedRevision revision
	failures := 0
	client := phone.Client{URL: url + "/v1/ios", Origin: origin}
	copies, err := client.Subscribe(ctx, limit)
	if err != nil {
		return err
	}
	log.Printf("Ready for native copy and paste (images=%v).", images)
	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case item, ok := <-copies:
			if !ok {
				return errors.New("UClip stream closed")
			}
			var result snapshot
			var err error
			if item.Kind == "image" && images {
				result, err = request(setImage(item.MIME, item.Data))
			} else if item.Kind == "text" {
				result, err = request(setText(item.Text))
			} else {
				continue
			}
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
		info, err := request(pull("allPromised"))
		if err != nil {
			return errors.New("could not check the iPhone pasteboard")
		}
		if info.revision == seen {
			continue
		}
		previous := seen
		seen = info.revision
		if images && info.firstTypeIsImage() && resolve != nil {
			mime, payload, resolved, err := resolve()
			if err != nil {
				log.Printf("iPhone image resolve failed: %v", err)
				if failedRevision == info.revision {
					failures++
				} else {
					failedRevision, failures = info.revision, 1
				}
				if failures < 3 {
					seen = previous
				}
				continue
			}
			if resolved != info.revision {
				continue
			}
			if len(payload) > 0 && len(payload) <= limit {
				if err := client.PushImage(ctx, mime, payload); err != nil {
					log.Printf("iPhone image not accepted by daemon (is it started with --images?): %v", err)
					if failedRevision == info.revision {
						failures++
					} else {
						failedRevision, failures = info.revision, 1
					}
					if failures < 3 {
						seen = previous
					}
					continue
				}
				log.Printf("sent iPhone image to desktop: %s %d bytes", mime, len(payload))
			} else {
				log.Printf("iPhone image skipped: mime=%q bytes=%d limit=%d", mime, len(payload), limit)
			}
			continue
		}
		if !info.offersText() {
			continue
		}
		// Resolving secondary rich representations can stall Notes for a minute.
		data, err := request(pull("promiseSecondary"))
		if err != nil {
			return errors.New("could not read the iPhone pasteboard")
		}
		text := data.text()
		if text == "" && data.listsTextAfterRichFormat() {
			data, err = request(pull("allResolved"))
			if err != nil {
				return errors.New("could not read the iPhone pasteboard text")
			}
			text = data.text()
		}
		seen = data.revision
		if text != "" && len(text) <= limit {
			if client.Push(ctx, text) != nil {
				return errors.New("could not send phone copy to the local UClip daemon")
			}
		}
	}
}
