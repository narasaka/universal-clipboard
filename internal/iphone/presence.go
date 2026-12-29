package iphone

import (
	"sync"
	"time"
)

const (
	appleCompany   = 0x004c
	nearbyInfoType = 0x10
	lockedActivity = 3
	screenActivity = 7
)

type presence struct {
	mu      sync.Mutex
	awake   map[string]time.Time
	slept   time.Time
	changed chan struct{}
	woke    chan struct{}
}

func newPresence() *presence {
	return &presence{awake: map[string]time.Time{}, changed: make(chan struct{}, 1), woke: make(chan struct{}, 1)}
}

func parseActivity(data []byte) (int, bool) {
	for len(data) >= 2 {
		kind, size := data[0], int(data[1])
		if len(data) < 2+size {
			return 0, false
		}
		if kind == nearbyInfoType && size >= 1 {
			return int(data[2] >> 4), true
		}
		data = data[2+size:]
	}
	return 0, false
}

func (p *presence) hear(address string, data []byte) {
	activity, ok := parseActivity(data)
	if !ok {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	_, wasAwake := p.awake[address]
	switch {
	case activity >= screenActivity:
		p.awake[address] = time.Now()
		if !wasAwake {
			notify(p.woke)
		}
	case activity == lockedActivity && wasAwake:
		delete(p.awake, address)
		p.slept = time.Now()
		notify(p.changed)
	default:
		delete(p.awake, address)
	}
}

func (p *presence) sleptSince(t time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return !p.slept.Before(t)
}

func (p *presence) forgetWake() {
	select {
	case <-p.woke:
	default:
	}
}

func notify(c chan<- struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}
