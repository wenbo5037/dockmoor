// Command dockmoord is the Dockmoor kernel daemon.
//
// It owns sessions, protocol handling (SSH/SFTP/Telnet/serial/port
// forwarding), the host library, credential access and helper process
// lifecycles. The SwiftUI app is only a front end and talks to this process
// over a local Unix domain socket.
//
// Usage:
//
//	dockmoord            start the daemon and serve the local IPC socket
//	dockmoord -version   print the version and exit
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"dockmoor/core/internal/credentials"
	"dockmoor/core/internal/forward"
	"dockmoor/core/internal/platform"
	"dockmoor/core/internal/rpc"
	"dockmoor/core/internal/security"
	serialpkg "dockmoor/core/internal/serial"
	"dockmoor/core/internal/session"
	sftppkg "dockmoor/core/internal/sftp"
	"dockmoor/core/internal/ssh"
	"dockmoor/core/internal/storage"
	"dockmoor/core/internal/telnet"
	"dockmoor/core/internal/vnc"
)

// version is the dockmoord kernel version. Release builds may override it
// with: go build -ldflags "-X main.version=<version>".
var version = "0.1.0-dev"

const programName = "dockmoord"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run 解析参数并执行对应模式，返回进程退出码。
func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet(programName, flag.ContinueOnError)
	fs.SetOutput(stderr)
	showVersion := fs.Bool("version", false, "print version and exit")
	fs.Usage = func() {
		fmt.Fprintf(stderr, "usage: %s [-version]\n", programName)
	}

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "%s: unexpected argument %q\n", programName, fs.Arg(0))
		return 2
	}

	if *showVersion {
		if _, err := fmt.Fprintf(stdout, "%s %s\n", programName, version); err != nil {
			fmt.Fprintf(stderr, "%s: %v\n", programName, err)
			return 1
		}
		return 0
	}

	return runDaemon(stderr)
}

// runDaemon 启动内核：准备 0700 数据目录、监听 0600 IPC socket、
// 提供 JSON-RPC 服务，直到收到 shutdown 请求或终止信号后退出。
func runDaemon(stderr io.Writer) int {
	logger := security.NewLogger(stderr)
	plat := platform.System()

	appDir, err := plat.AppSupportDir()
	if err != nil {
		logger.Printf("fatal: %v", err)
		return 1
	}
	runDir, err := plat.RunDir()
	if err != nil {
		logger.Printf("fatal: %v", err)
		return 1
	}
	if err := platform.EnsurePrivateDir(appDir); err != nil {
		logger.Printf("fatal: %v", err)
		return 1
	}
	dbPath, err := plat.DatabasePath()
	if err != nil {
		logger.Printf("fatal: %v", err)
		return 1
	}
	hosts, err := storage.Open(dbPath)
	if err != nil {
		logger.Printf("fatal: open host library: %v", err)
		return 1
	}
	defer func() { _ = hosts.Close() }()
	if err := platform.EnsurePrivateDir(runDir); err != nil {
		logger.Printf("fatal: %v", err)
		return 1
	}

	sshPath, err := plat.SSHPath()
	if err != nil {
		logger.Printf("fatal: %v", err)
		return 1
	}
	sshConfigPath, err := plat.SSHConfigPath()
	if err != nil {
		logger.Printf("fatal: %v", err)
		return 1
	}
	askpassPath, err := plat.AskpassPath()
	if err != nil {
		// askpass 只在注入凭据时需要；未打包辅助程序时仍允许交互式 SSH 会话启动。
		logger.Printf("warning: askpass helper unavailable: %v", err)
		askpassPath = ""
	}
	sshResolver, err := ssh.NewResolverWithAskpass(sshPath, sshConfigPath, askpassPath)
	if err != nil {
		logger.Printf("fatal: initialize ssh config resolver: %v", err)
		return 1
	}

	// ControlMaster：socket 放在应用支持目录的 control/ 子目录（0700），
	// 启动时清理遗留 socket。Windows 等不支持的平台降级为普通连接。
	controlDir, err := plat.ControlMasterDir()
	if err != nil {
		logger.Printf("fatal: resolve control master dir: %v", err)
		return 1
	}
	control, err := ssh.NewControlManager(sshResolver, controlDir)
	if err != nil && !errors.Is(err, ssh.ErrControlMasterUnsupported) {
		logger.Printf("fatal: initialize control master: %v", err)
		return 1
	}
	if errors.Is(err, ssh.ErrControlMasterUnsupported) {
		logger.Printf("warning: ControlMaster unavailable (%v); using direct SSH connections", err)
		control = nil
	}
	if control != nil {
		// defer 顺序：先注册 control.Close、后注册 sessions.CloseAll，
		// 退出时先关闭会话（结束主 ssh 进程），再清理 control socket。
		defer func() { _ = control.Close() }()
	}

	sockPath := filepath.Join(runDir, rpc.SocketFileName)
	ln, err := platform.ListenIPC(sockPath)
	if err != nil {
		logger.Printf("fatal: %v", err)
		return 1
	}

	shellPath, err := plat.ShellPath()
	if err != nil {
		_ = ln.Close()
		logger.Printf("fatal: %v", err)
		return 1
	}
	sessions := session.NewManagerWithSSHAndControl(shellPath, sshResolver, control)
	serialManager := serialpkg.NewManager()
	sessions.SetSerialOpener(serialManager)
	// Telnet 连接器始终可用，但 RPC 层默认关闭（telnetEnabled=false），
	// 必须由用户通过 telnet.setEnabled(confirmInsecure=true) 显式启用。
	sessions.SetTelnetOpener(telnet.NewManager())
	if rdpHelperPath, err := plat.RDPHelperPath(); err != nil {
		// 未打包 RDP helper 时仅记录告警，RDP 会话返回不可用；不阻断其他会话。
		logger.Printf("warning: RDP helper unavailable: %v", err)
	} else {
		sessions.SetRDPHelper(rdpHelperPath)
	}
	if vncHelperPath, err := plat.VNCHelperPath(); err != nil {
		// 未打包 VNC helper 时仅记录告警，VNC 会话返回不可用；不阻断其他会话。
		logger.Printf("warning: VNC helper unavailable: %v", err)
	} else if vncTunnel, tunnelErr := vnc.NewSSHTunnelOpener(sshResolver, control); tunnelErr != nil {
		logger.Printf("warning: VNC SSH tunnel unavailable: %v", tunnelErr)
	} else {
		sessions.SetVNCHelper(vncHelperPath)
		sessions.SetVNCTunnelOpener(vncTunnel)
	}
	defer sessions.CloseAll()

	// 端口转发管理器：defer 注册在 sessions.CloseAll 之后，退出时先取消全部
	// 转发（此时主连接仍存活，可发送 ssh -O cancel），再关闭会话与 ControlMaster。
	forwards := forward.NewManager(sshResolver, control)
	defer forwards.Close()

	// SFTP 会话管理器：defer 注册在 forwards.Close 之后，退出时先结束 SFTP
	// 子进程，再取消端口转发、关闭终端会话与 ControlMaster。
	sftpSessions := sftppkg.NewManager(sshResolver, control)
	if err := sftpSessions.AttachTransferStore(hosts); err != nil {
		logger.Printf("warning: restore SFTP transfer history: %v", err)
	}
	defer sftpSessions.Close()

	var credentialStore credentials.SecretStore
	if securityPath, err := plat.SecurityPath(); err != nil {
		logger.Printf("warning: credential store unavailable: %v", err)
	} else if store, err := credentials.NewKeychainStore(securityPath); err != nil {
		logger.Printf("warning: credential store unavailable: %v", err)
	} else {
		credentialStore = store
	}

	srv, err := rpc.NewServer(rpc.Config{
		Listener:    ln,
		Logger:      logger,
		CoreVersion: version,
		Sessions:    sessions,
		Hosts:       hosts,
		SSHResolver: sshResolver,
		Forwards:    forwards,
		SFTP:        sftpSessions,
		Credentials: credentialStore,
		Serial:      serialManager,
	})
	if err != nil {
		_ = ln.Close()
		logger.Printf("fatal: %v", err)
		return 1
	}
	logger.Printf("%s %s listening on %s", programName, version, sockPath)

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	done := make(chan struct{})
	go func() {
		select {
		case sig := <-sigCh:
			logger.Printf("received signal %s, shutting down", sig)
			_ = srv.Close()
		case <-done:
		}
	}()

	serveErr := srv.Serve()
	close(done)
	if serveErr != nil {
		logger.Printf("serve error: %v", serveErr)
		return 1
	}
	logger.Printf("%s stopped", programName)
	return 0
}
