//go:build windows

package clients

import (
	"os/exec"
	"strconv"
)

// prepareProcessTreeCancellation terminates the child's whole process tree on
// cancellation, falling back to killing the direct child if taskkill fails.
func prepareProcessTreeCancellation(cmd *exec.Cmd) {
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		killTree := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid))
		if err := killTree.Run(); err != nil {
			return cmd.Process.Kill()
		}
		return nil
	}
}
