package cli

import (
	"context"
	"errors"
)

// install.sh supports Linux and macOS. Windows uses a standalone executable.
func (c *client) uninstall(context.Context) error {
	return errors.New("stop CatDori and remove the Windows executable using the original installation method")
}
