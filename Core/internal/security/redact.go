// Package security 提供安全基础能力：日志脱敏等。
//
// 约定：密码、私钥、口令、token 一律不得出现在日志、错误信息或命令行参数中。
// 本包是最后一道防线，在日志写入前对常见敏感模式做脱敏替换；
// 但调用方仍不应主动把敏感值拼进日志。
package security

import (
	"io"
	"log"
	"regexp"
	"sync"
)

// Redacted 是脱敏后替换敏感值的占位符。
const Redacted = "[REDACTED]"

// LogPrefix 是所有 Dockmoor 日志的统一前缀。
const LogPrefix = "Dockmoor "

var (
	// 完整 PEM 私钥块（RSA / EC / DSA / OPENSSH / PKCS#8 等）。
	pemBlockPattern = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?-----END [A-Z0-9 ]*PRIVATE KEY-----`)

	// 只有 BEGIN 没有 END 的残缺私钥块：从 BEGIN 起一直脱敏到文本末尾。
	pemUnclosedPattern = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*$`)

	// HTTP 风格认证头：Authorization: Bearer/Basic/Digest <credential>。
	authHeaderPattern = regexp.MustCompile(`(?i)\b(authorization\s*:\s*)(?:bearer|basic|digest)\s+\S+`)

	// 独立的 Bearer token（长度至少 8，避免误伤普通单词）。
	bearerPattern = regexp.MustCompile(`(?i)\b(bearer)\s+[A-Za-z0-9._~+/=-]{8,}`)

	// URL 中的 user:password@ 部分（例如 ssh://alice:hunter2@host）。
	urlUserInfoPattern = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://)([^/\s:@]+):([^/\s@]*)@`)

	// key=value / key: value / JSON 形式的敏感字段。
	// 键名两侧允许引号，值支持 "..."、'...' 或裸 token。
	secretAssignPattern = regexp.MustCompile(
		`(?i)(["']?\b(?:password|passwd|passphrase|secret|token|apikey|api_key|access_token|refresh_token|private_key|client_secret)\b["']?\s*[:=]\s*)("(?:[^"\\]|\\.)*"|'[^']*'|[^\s,;]+)`,
	)
)

// Redact 对 s 中的敏感内容做脱敏替换，返回脱敏后的字符串。
// 该函数是幂等的：Redact(Redact(s)) == Redact(s)。
func Redact(s string) string {
	if s == "" {
		return s
	}
	s = pemBlockPattern.ReplaceAllString(s, Redacted)
	s = pemUnclosedPattern.ReplaceAllString(s, Redacted)
	s = authHeaderPattern.ReplaceAllString(s, "${1}"+Redacted)
	s = bearerPattern.ReplaceAllString(s, "${1} "+Redacted)
	s = urlUserInfoPattern.ReplaceAllString(s, "${1}"+Redacted+"@")
	s = secretAssignPattern.ReplaceAllString(s, "${1}"+Redacted)
	return s
}

// Writer 是写入前做脱敏的 io.Writer 包装。
//
// 脱敏按每次 Write 调用独立进行：标准库 log.Logger 每次输出都是整行单次写入，
// 因此可以覆盖整行；如果调用方把一行拆成多次 Write，跨片段的敏感模式不会被识别。
type Writer struct {
	mu sync.Mutex
	w  io.Writer
}

// NewWriter 返回包装 w 的脱敏 Writer。
func NewWriter(w io.Writer) *Writer {
	return &Writer{w: w}
}

// Write 实现 io.Writer：先脱敏，再写入底层 w。
// 成功时返回 len(p)，让上层（如 log.Logger）认为整段已被接收。
func (w *Writer) Write(p []byte) (int, error) {
	redacted := Redact(string(p))
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, err := io.WriteString(w.w, redacted); err != nil {
		return 0, err
	}
	return len(p), nil
}

// NewLogger 返回带 Dockmoor 前缀、写入前自动脱敏的标准库 Logger。
func NewLogger(w io.Writer) *log.Logger {
	return log.New(NewWriter(w), LogPrefix, log.LstdFlags)
}
