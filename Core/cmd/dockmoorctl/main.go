// Command dockmoorctl 是 Dockmoor Go 内核的最小调试/测试客户端。
//
// 用法：
//
//	dockmoorctl [-socket <path>] handshake
//	dockmoorctl [-socket <path>] ping
//	dockmoorctl [-socket <path>] shutdown
//
// 默认 socket 路径为 <应用支持目录>/run/core.sock。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"dockmoor/core/internal/platform"
	"dockmoor/core/internal/rpc"
)

const (
	clientName    = "dockmoorctl"
	clientVersion = "0.1.0"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet(clientName, flag.ContinueOnError)
	fs.SetOutput(stderr)
	socketPath := fs.String("socket", "", "dockmoord socket path (default: <app support>/run/core.sock)")

	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if fs.NArg() != 1 {
		fmt.Fprintf(stderr, "usage: %s [-socket path] <handshake|ping|shutdown>\n", clientName)
		return 2
	}
	command := fs.Arg(0)

	path := *socketPath
	if path == "" {
		runDir, err := platform.System().RunDir()
		if err != nil {
			fmt.Fprintf(stderr, "%s: %v\n", clientName, err)
			return 1
		}
		path = filepath.Join(runDir, rpc.SocketFileName)
	}

	client, err := rpc.Dial(path)
	if err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", clientName, err)
		return 1
	}
	defer client.Close()

	var result any
	switch command {
	case "handshake":
		result, err = client.Handshake(clientName, clientVersion)
	case "ping":
		if _, err = client.Handshake(clientName, clientVersion); err == nil {
			result, err = client.Ping()
		}
	case "shutdown":
		if _, err = client.Handshake(clientName, clientVersion); err == nil {
			if err = client.Shutdown(); err == nil {
				result = rpc.ShutdownResult{OK: true}
			}
		}
	default:
		fmt.Fprintf(stderr, "%s: unknown command %q\n", clientName, command)
		return 2
	}
	if err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", clientName, err)
		return 1
	}

	data, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", clientName, err)
		return 1
	}
	fmt.Fprintln(stdout, string(data))
	return 0
}
