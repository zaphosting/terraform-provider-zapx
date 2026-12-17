package provider

import (
	"context"
	"errors"
	"time"

	"github.com/zaphosting/zapx-go/zapx"
)

// sshKeyWait limits how long an apply waits for SSH keys to reach the vServer
// (normally a few seconds).
const sshKeyWait = 5 * time.Minute

func assignmentKeyID(a zapx.SSHKeyAssignment) string {
	if a.SSHKeyID != "" {
		return a.SSHKeyID
	}
	return a.ID
}

// waitForSSHKeys waits until the assigned keys are on the vServer.
func waitForSSHKeys(ctx context.Context, c *zapx.Client, vserverID string, keys ...string) error {
	ctx, cancel := context.WithTimeout(ctx, sshKeyWait)
	defer cancel()
	_, err := c.SSHKeys.WaitUntilApplied(ctx, vserverID, keys...)
	return err
}

func sshKeyWaitText(err error) string {
	var de *zapx.SSHKeyDeployError
	switch {
	case errors.As(err, &de):
		return err.Error() + ". Make sure the vServer is running; the next apply assigns the key again."
	case errors.Is(err, zapx.ErrSSHKeyServerStopped):
		return "The vServer is stopped. The key is assigned and ZapX installs it once the vServer runs. If that fails, the next apply assigns it again."
	}
	return "The key is assigned, but ZapX has not confirmed yet that it is on the vServer: " + err.Error()
}
