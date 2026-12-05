//go:build !aix && !darwin && !dragonfly && !freebsd && !linux && !netbsd && !openbsd

package localstorage

import "errors"

type Lock struct{}

func Acquire(string) (*Lock, error) {
	return nil, errors.New("local storage process locks are unsupported on this platform")
}

func (*Lock) Close() error { return nil }
