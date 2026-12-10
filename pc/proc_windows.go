//go:build windows

package main

import (
	"os/exec"
	"strconv"
	"strings"
	"syscall"
)

func hideConsole(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
}

// killPortOwner closes whatever program is holding Home TV's port (an old copy).
func killPortOwner() {
	nc := exec.Command("netstat", "-ano", "-p", "tcp")
	hideConsole(nc)
	out, err := nc.Output()
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		// "0.0.0.0:0" as the remote address means "listening" (works in any Windows language)
		if len(f) >= 5 && f[1] == listenAddr && f[2] == "0.0.0.0:0" {
			if pid, err := strconv.Atoi(f[4]); err == nil && pid > 0 {
				k := exec.Command("taskkill", "/F", "/PID", strconv.Itoa(pid))
				hideConsole(k)
				k.Run()
			}
		}
	}
}
