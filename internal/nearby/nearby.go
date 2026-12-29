package nearby

import (
	"context"
	"errors"
	"time"
)

var ErrUnavailable = errors.New("Bluetooth signals unavailable")

type Advert struct {
	Address string
	Data    []byte
}

const availabilityPoll = 30 * time.Second

func UntilAvailable(ctx context.Context, fn func(context.Context) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	found := make(chan struct{})
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(availabilityPoll):
			}
			if available(ctx) {
				close(found)
				cancel()
				return
			}
		}
	}()
	err := fn(ctx)
	select {
	case <-found:
		return nil
	default:
		return err
	}
}
