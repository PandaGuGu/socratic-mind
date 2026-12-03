// Package asr 是本机语音转写：给没有 Web Speech 的浏览器（Firefox）一条退路。
//
// 与 Java 版 AsrService 一一对应：命令是本机进程（当前实现是 Windows 自带的 System.Speech
// 识别器），写临时文件、转完即删，不联网、不落库。
// 为什么用外部进程而不是 Go 库：离线构建不该再引一个大依赖，系统语音包已经在本机。
// 要换 Vosk/Whisper，只改这一条命令。
package asr

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// 三种失败要分开：配置缺失（503）、音频不对（400）、转写失败（503 带原因）。
// 混成一个 error 会让页面把"没配"显示成"没听清"。
var (
	ErrUnavailable = errors.New("这个环境没有配置本地语音转写服务")
	ErrEmptyAudio  = errors.New("音频是空的")
	ErrTooLong     = errors.New("录音太长了")
	ErrTimeout     = errors.New("语音转写超时")
	ErrFailed      = errors.New("语音转写失败")
)

// maxTextRunes 与 Java 版一致：一段话转出两千字已经远超产品需要的长度。
const maxTextRunes = 2000

// Service 是一条"音频文件 → 文本"的本机命令。
type Service struct {
	command string
	timeout time.Duration
}

// New 建转写器。command 为空表示没配：此时 Available 为假，接口回 503，不假装成功。
func New(command string, timeoutSeconds int) *Service {
	if timeoutSeconds < 5 {
		timeoutSeconds = 30
	}
	return &Service{command: strings.TrimSpace(command), timeout: time.Duration(timeoutSeconds) * time.Second}
}

// Available 判断有没有配置转写命令。
func (s *Service) Available() bool { return s != nil && s.command != "" }

// Command 给日志用：只露脚本名，不把整条命令行写进日志。
func (s *Service) Command() string {
	if !s.Available() {
		return ""
	}
	parts := SplitCommand(s.command)
	for i := len(parts) - 1; i >= 0; i-- {
		if strings.HasSuffix(strings.ToLower(parts[i]), ".ps1") ||
			strings.HasSuffix(strings.ToLower(parts[i]), ".exe") {
			return filepath.Base(parts[i])
		}
	}
	return filepath.Base(parts[0])
}

// Transcribe 转写一段 WAV（16k、单声道、16 bit 最稳）。
// 空文本不是错误：可能只是没说话。
func (s *Service) Transcribe(wav []byte) (string, error) {
	if !s.Available() {
		return "", ErrUnavailable
	}
	if len(wav) == 0 {
		return "", ErrEmptyAudio
	}

	dir, err := os.MkdirTemp("", "socratic-asr-")
	if err != nil {
		return "", fmt.Errorf("%w：%v", ErrFailed, err)
	}
	defer os.RemoveAll(dir)

	wavPath := filepath.Join(dir, "in.wav")
	resultPath := filepath.Join(dir, "out.txt")
	if err := os.WriteFile(wavPath, wav, 0o600); err != nil {
		return "", fmt.Errorf("%w：%v", ErrFailed, err)
	}

	command := strings.ReplaceAll(s.command, "{file}", wavPath)
	command = strings.ReplaceAll(command, "{result}", resultPath)
	parts := SplitCommand(command)
	if len(parts) == 0 {
		return "", ErrUnavailable
	}

	ctx, cancel := context.WithTimeout(context.Background(), s.timeout)
	defer cancel()

	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, parts[0], parts[1:]...)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	runErr := cmd.Run()

	if ctx.Err() == context.DeadlineExceeded {
		return "", ErrTimeout
	}
	if runErr != nil {
		// 只留最后一行：PowerShell 的报错前面有一堆栈，写进响应对用户没意义。
		detail := lastLine(stderr.String())
		if detail == "" {
			detail = lastLine(runErr.Error())
		}
		return "", fmt.Errorf("%w：%s", ErrFailed, detail)
	}

	// 优先读结果文件：命令行工具经管道输出中文常被系统代码页改坏。
	text := stdout.String()
	if strings.Contains(s.command, "{result}") {
		if raw, err := os.ReadFile(resultPath); err == nil {
			text = string(raw)
		}
	}
	text = strings.TrimSpace(strings.TrimPrefix(text, "\ufeff"))
	if r := []rune(text); len(r) > maxTextRunes {
		text = string(r[:maxTextRunes])
	}
	return text, nil
}

// DefaultCommand 在本机找那份随仓库带过来的转写脚本。
//
// Java 的 h2 档把这条命令写在 application-h2.yml 里，所以桌面上一开就有语音；
// Go 没有 profile 这一层，就按"就地找、找不到往上找"的办法补上同样的默认值。
// 找不到就空着——没配就是没配，接口会如实回 503。
func DefaultCommand() string {
	candidates := []string{
		filepath.FromSlash("../scripts/asr_transcribe.ps1"),
		filepath.FromSlash("scripts/asr_transcribe.ps1"),
	}
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), "..", "scripts", "asr_transcribe.ps1"))
	}
	for _, path := range candidates {
		if abs, err := filepath.Abs(path); err == nil {
			if st, err := os.Stat(abs); err == nil && !st.IsDir() {
				return `powershell -NoProfile -ExecutionPolicy Bypass -File ` + abs + ` -Path {file} -Result {result}`
			}
		}
	}
	return ""
}

// SplitCommand 按空白切分，引号内的空格保留。
// 与 Java 版同一个规则：命令里可能有被引号包住的路径。
func SplitCommand(command string) []string {
	out := make([]string, 0, 8)
	var cur strings.Builder
	quoted := false
	for _, r := range command {
		switch {
		case r == '"':
			quoted = !quoted
		case (r == ' ' || r == '\t' || r == '\n' || r == '\r') && !quoted:
			if cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
			}
		default:
			cur.WriteRune(r)
		}
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

func lastLine(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if line := strings.TrimSpace(lines[i]); line != "" {
			if r := []rune(line); len(r) > 160 {
				return string(r[:160]) + "…"
			}
			return line
		}
	}
	return ""
}
