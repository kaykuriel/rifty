package main

import (
	"os/exec"
	"syscall"
)

// lancarInstalador roda o binário novo com "instalar", destacado, para ele sobreviver
// quando o daemon atual (que o chamou) for parado pela própria instalação.
func lancarInstalador(bin string) error {
	c := exec.Command(bin, "instalar")
	c.Dir = "/"
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return c.Start()
}
