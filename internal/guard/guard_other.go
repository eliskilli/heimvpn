//go:build !linux && !windows

package guard

import "errors"

var errUnsupported = errors.New("die Notsperre gibt es bisher nur für Windows und Linux")

func Lock() error   { return errUnsupported }
func Unlock() error { return nil }
func Locked() bool  { return false }

func Acquire() (release func(), err error) { return func() {}, nil }
