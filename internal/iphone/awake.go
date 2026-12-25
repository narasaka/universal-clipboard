package iphone

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/narasaka/universal-clipboard/internal/nearby"
	"github.com/narasaka/universal-clipboard/internal/phone"
)

const (
	lockSlack      = 2 * time.Second
	sleepProofWait = 5 * time.Second
	usbPoll        = 3 * time.Second
)

var errAsleep = errors.New("iPhone asleep")

func RunWhileAwake(ctx context.Context, id string, wifi bool, port, limit int) error {
	stayConnected := func(ctx context.Context) error { return Run(ctx, id, wifi, port, limit) }
	if !wifi {
		return stayConnected(ctx)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	adverts, err := nearby.Listen(ctx, appleCompany)
	if errors.Is(err, nearby.ErrUnavailable) {
		log.Printf("iphone: %v, staying connected while the iPhone sleeps", err)
		return nearby.UntilAvailable(ctx, stayConnected)
	}
	if err != nil {
		return err
	}
	near := newPresence()
	bluetoothOff := make(chan struct{})
	go func() {
		defer close(bluetoothOff)
		for advert := range adverts {
			near.hear(advert.Address, advert.Data)
		}
	}()
	client := phone.Client{URL: fmt.Sprintf("http://127.0.0.1:%d/v1/ios", port), Origin: origin}
	copies, err := client.Subscribe(ctx, limit)
	if err != nil {
		return err
	}
	s := &awakeSync{near: near, copies: newestOnly(ctx, copies), push: func(ctx context.Context, text string) error { return pushText(ctx, client, text, limit) }}
	s.onUSB = func() bool {
		device, _ := usbPhone(usbDevices(ctx), id)
		return device.Properties.SerialNumber != ""
	}
	for allowMount := true; ; allowMount = false {
		err := runBridge(ctx, id, wifi, allowMount, s.sync)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, errStreamClosed) {
			return err
		}
		if errors.Is(err, errAsleep) {
			log.Print("iphone: asleep, link closed until it wakes")
			if err := s.waitForWake(ctx, bluetoothOff); err != nil {
				return err
			}
			log.Print("iphone: awake, connecting")
			continue
		}
		if err != nil {
			log.Printf("iphone: %v, reconnecting", err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-bluetoothOff:
			return errors.New("Bluetooth turned off")
		case <-time.After(time.Second):
		}
	}
}

var errStreamClosed = errors.New("UClip stream closed")

type awakeSync struct {
	near    *presence
	copies  <-chan string
	push    func(context.Context, string) error
	onUSB   func() bool
	seen    revision
	noticed revision
	waiting string
}

func (s *awakeSync) waitForWake(ctx context.Context, bluetoothOff <-chan struct{}) error {
	usb := time.NewTicker(usbPoll)
	defer usb.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-bluetoothOff:
			return errors.New("Bluetooth turned off")
		case text, ok := <-s.copies:
			if !ok {
				return errStreamClosed
			}
			s.waiting = text
		case <-s.near.woke:
			return nil
		case <-usb.C:
			if s.onUSB() {
				return nil
			}
		}
	}
}

func (s *awakeSync) sync(ctx context.Context, request requestFunc, events, locks <-chan struct{}) error {
	if err := s.catchUp(ctx, request); err != nil {
		return err
	}
	log.Print("Ready for native text copy and paste.")
	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()
	var lockedAt time.Time
	var giveUp <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case text, ok := <-s.copies:
			if !ok {
				return errStreamClosed
			}
			s.waiting = text
			if err := s.deliver(request); err != nil {
				return err
			}
			continue
		case <-locks:
			lockedAt, giveUp = time.Now().Add(-lockSlack), time.After(sleepProofWait)
		case <-s.near.changed:
		case <-giveUp:
			lockedAt, giveUp = time.Time{}, nil
			continue
		case _, ok := <-events:
			if !ok {
				return errors.New("iPhone notifications stopped")
			}
			if err := s.fetch(ctx, request); err != nil {
				return err
			}
			continue
		case <-ticker.C:
			if err := s.fetch(ctx, request); err != nil {
				return err
			}
			continue
		}
		if !lockedAt.IsZero() && s.near.sleptSince(lockedAt) && !s.onUSB() {
			if err := s.fetch(ctx, request); err != nil {
				return err
			}
			s.near.forgetWake()
			return errAsleep
		}
	}
}

func newestOnly(ctx context.Context, in <-chan string) <-chan string {
	out := make(chan string)
	go func() {
		defer close(out)
		var newest string
		var ready chan<- string
		for {
			select {
			case <-ctx.Done():
				return
			case text, ok := <-in:
				if !ok {
					return
				}
				newest, ready = text, out
			case ready <- newest:
				ready = nil
			}
		}
	}()
	return out
}

func (s *awakeSync) catchUp(ctx context.Context, request requestFunc) error {
	select {
	case text, ok := <-s.copies:
		if !ok {
			return errStreamClosed
		}
		s.waiting = text
	default:
	}
	info, err := request(pull("allPromised"))
	if err != nil {
		return errors.New("could not read the iPhone pasteboard revision")
	}
	first := s.noticed == revision{}
	if first {
		s.seen, s.noticed = info.revision, info.revision
	}
	if s.waiting != "" && info.revision == s.noticed {
		return s.deliver(request)
	}
	s.waiting = ""
	return s.fetch(ctx, request)
}

func (s *awakeSync) deliver(request requestFunc) error {
	result, err := request(setText(s.waiting))
	if err != nil {
		return errors.New("could not write the iPhone pasteboard")
	}
	s.waiting = ""
	s.seen, s.noticed = result.revision, result.revision
	return nil
}

func (s *awakeSync) fetch(ctx context.Context, request requestFunc) error {
	latest, text, err := newText(request, s.seen)
	if errors.Is(err, errTextNotReady) {
		s.noticed = latest
		return nil
	}
	if err != nil {
		return err
	}
	if err := s.push(ctx, text); err != nil {
		return err
	}
	s.seen, s.noticed = latest, latest
	return nil
}
