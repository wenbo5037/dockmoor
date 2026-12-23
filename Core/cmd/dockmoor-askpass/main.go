// Command dockmoor-askpass is the OpenSSH SSH_ASKPASS helper bundled with
// Dockmoor. OpenSSH invokes it with the prompt as argv[1]; the helper ignores
// the prompt text, reads one credential line from inherited file descriptor 3
// (supplied by dockmoord via ExtraFiles) and writes it to stdout for OpenSSH.
//
// No credential is ever placed in argv, environment variables, files or logs.
package main

import (
	"os"

	"dockmoor/core/internal/ssh"
)

func main() {
	// 需要至少一个 prompt 参数（OpenSSH 固定传入），不解析/不记录其内容。
	if len(os.Args) < 2 {
		os.Exit(2)
	}
	os.Exit(ssh.AskpassMain(os.Stdout, os.NewFile(3, "askpass-fd")))
}
