package main

import (
	"os"
	"os/exec"
	"syscall"
)

// lancarInstalador roda o binário novo com "instalar", destacado, para ele sobreviver
// quando o daemon atual (que o chamou) for parado pela própria instalação.
func lancarInstalador(bin string) error {
	c := exec.Command(bin, "instalar")
	c.Dir = os.Getenv("SystemRoot")
	// DETACHED_PROCESS | CREATE_NEW_PROCESS_GROUP
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x00000008 | 0x00000200}
	return c.Start()
}
