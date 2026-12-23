//go:build !linux

package terminal

import (
	"context"
	"errors"
	"fmt"
	"os"
)

// Start only works on Linux.
func (s Spawner) Start(context.Context, Account, string, Size) (Shell, error) {
	return nil, errors.ErrUnsupported
}

// HelperMain only works on Linux.
func HelperMain() int {
	fmt.Fprintln(os.Stderr, "terminals only work on Linux")

	return 1
}
