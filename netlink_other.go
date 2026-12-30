//go:build !linux

package main

import (
	"context"
	"errors"
)

func watchLinks(context.Context) (<-chan error, error) {
	return nil, errors.New("networkd-watcher requires Linux")
}
