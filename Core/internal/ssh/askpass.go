package ssh

import (
	"errors"
	"io"
	"os"
)

// MaxAskpassSecretBytes 是 askpass 辅助程序接受的最长凭据字节数。
const MaxAskpassSecretBytes = 4096

// ErrAskpassSecret 表示从继承 FD 读取到的凭据无效（为空、超长或读取失败）。
var ErrAskpassSecret = errors.New("ssh: invalid askpass secret")

// ReadAskpassSecret 从 r 读取一行凭据（直到 '\n' 或 EOF），去除行尾换行，
// 不读取该行之后的任何字节，确保同一管道中的后续凭据留给下一次 askpass 调用。
// 不缓冲、不预读，避免从共享管道中多消费下一轮 prompt 的凭据。
func ReadAskpassSecret(r io.Reader) ([]byte, error) {
	if r == nil {
		return nil, ErrAskpassSecret
	}
	secret := make([]byte, 0, 64)
	var b [1]byte
	for {
		n, err := r.Read(b[:])
		if n == 1 {
			if b[0] == '\n' {
				break
			}
			if len(secret) >= MaxAskpassSecretBytes {
				zeroBytes(secret)
				return nil, ErrAskpassSecret
			}
			secret = append(secret, b[0])
			continue
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			zeroBytes(secret)
			return nil, ErrAskpassSecret
		}
	}
	if n := len(secret); n > 0 && secret[n-1] == '\r' {
		secret = secret[:n-1]
	}
	if len(secret) == 0 {
		zeroBytes(secret)
		return nil, ErrAskpassSecret
	}
	return secret, nil
}

// AskpassMain 是 dockmoor-askpass 辅助程序的入口逻辑：
// 从继承的 fd 3 读取一行凭据并写到 stdout（仅供 OpenSSH 读取），
// 不读取也不记录 OpenSSH 传入的 prompt 参数，不打印任何错误信息。
// 成功返回 0，失败返回 1。
func AskpassMain(stdout io.Writer, fd3 *os.File) int {
	if stdout == nil || fd3 == nil {
		return 1
	}
	secret, err := ReadAskpassSecret(fd3)
	if err != nil {
		return 1
	}
	defer zeroBytes(secret)
	line := make([]byte, 0, len(secret)+1)
	line = append(line, secret...)
	line = append(line, '\n')
	defer zeroBytes(line)
	if _, err := stdout.Write(line); err != nil {
		return 1
	}
	return 0
}

func zeroBytes(b []byte) {
	for i := range b {
		b[i] = 0
	}
}
