package iphone

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func activityData(activity byte) []byte { return []byte{nearbyInfoType, 2, activity << 4, 0x1d} }

type awakePhone struct {
	board  snapshot
	copies chan string
	events chan struct{}
	locks  chan struct{}
	pushed []string
	sync   *awakeSync
	done   chan error
}

func boardWith(count int64, text string) snapshot {
	return snapshot{revision{"board", count}, []any{dict{"types": []any{textTypes[0]}, "data": dict{textTypes[0]: dict{"data": []byte(text)}}}}}
}

func newAwakePhone() *awakePhone {
	p := &awakePhone{board: boardWith(1, "old"), copies: make(chan string), done: make(chan error, 1)}
	p.sync = &awakeSync{near: newPresence(), copies: p.copies, onUSB: func() bool { return false }, push: func(_ context.Context, text string) error {
		if text != "" {
			p.pushed = append(p.pushed, text)
		}
		return nil
	}}
	return p
}

func (p *awakePhone) request(req dict) (snapshot, error) {
	if req["command"] == "SET" {
		p.board = snapshot{revision{"board", p.board.count + 1}, req["items"].([]any)}
	}
	return p.board, nil
}

func (p *awakePhone) connect(t *testing.T) {
	p.events, p.locks = make(chan struct{}, 1), make(chan struct{}, 1)
	go func() { p.done <- p.sync.sync(t.Context(), p.request, p.events, p.locks) }()
	synctest.Wait()
}

func (p *awakePhone) closed() error {
	synctest.Wait()
	select {
	case err := <-p.done:
		return err
	default:
		return nil
	}
}

func TestLinkClosesOnlyWhenSleepIsCertain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newAwakePhone()
		p.connect(t)
		p.sync.near.hear("neighbor", activityData(screenActivity))
		p.sync.near.hear("neighbor", activityData(lockedActivity))
		time.Sleep(time.Minute)
		if err := p.closed(); err != nil {
			t.Fatalf("a neighbor's phone closed the link: %v", err)
		}
		p.locks <- struct{}{}
		time.Sleep(time.Minute)
		if err := p.closed(); err != nil {
			t.Fatalf("closed without hearing the phone over Bluetooth: %v", err)
		}
		p.sync.near.hear("phone", activityData(screenActivity))
		p.locks <- struct{}{}
		time.Sleep(100 * time.Millisecond)
		p.sync.near.hear("phone", activityData(lockedActivity))
		if err := p.closed(); !errors.Is(err, errAsleep) {
			t.Fatalf("locked and heard over Bluetooth: %v", err)
		}
	})
}

func TestCopyMadeWhileThePhoneSleepsIsThereOnWake(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newAwakePhone()
		p.connect(t)
		p.sync.near.hear("phone", activityData(screenActivity))
		p.locks <- struct{}{}
		p.sync.near.hear("phone", activityData(lockedActivity))
		if err := p.closed(); !errors.Is(err, errAsleep) {
			t.Fatal(err)
		}
		woke := make(chan error, 1)
		go func() { woke <- p.sync.waitForWake(t.Context(), nil) }()
		p.copies <- "older"
		p.copies <- "newest"
		time.Sleep(time.Hour)
		synctest.Wait()
		if len(woke) != 0 {
			t.Fatal("reconnected without a wake signal")
		}
		p.sync.near.hear("new address", activityData(screenActivity))
		synctest.Wait()
		if len(woke) != 1 {
			t.Fatal("did not reconnect on wake")
		}
		p.connect(t)
		if got := p.board.text(); got != "newest" {
			t.Fatalf("iPhone clipboard after waking: %q", got)
		}
		p.board = boardWith(50, "from the phone")
		p.events <- struct{}{}
		synctest.Wait()
		if len(p.pushed) != 1 || p.pushed[0] != "from the phone" {
			t.Fatalf("pushed %q", p.pushed)
		}
	})
}

func TestPhoneCopyMadeBeforeReconnectingWins(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newAwakePhone()
		p.connect(t)
		p.locks <- struct{}{}
		p.sync.near.hear("phone", activityData(screenActivity))
		p.sync.near.hear("phone", activityData(lockedActivity))
		if err := p.closed(); !errors.Is(err, errAsleep) {
			t.Fatal(err)
		}
		p.sync.waiting = "older computer copy"
		p.board = boardWith(9, "newer phone copy")
		p.connect(t)
		if len(p.pushed) != 1 || p.pushed[0] != "newer phone copy" || p.board.text() != "newer phone copy" {
			t.Fatalf("pushed %q, iPhone has %q", p.pushed, p.board.text())
		}
	})
}
