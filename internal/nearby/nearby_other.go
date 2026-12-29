//go:build !linux

package nearby

import "context"

func Listen(context.Context, uint16) (<-chan Advert, error) { return nil, ErrUnavailable }

func available(context.Context) bool { return false }
