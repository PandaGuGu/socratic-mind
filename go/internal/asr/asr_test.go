package asr

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestSplitCommand(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{`powershell -NoProfile -File a.ps1`, []string{"powershell", "-NoProfile", "-File", "a.ps1"}},
		{`cmd /c "C:\Program Files\tool.exe" -x`, []string{"cmd", "/c", `C:\Program Files\tool.exe`, "-x"}},
		{"  a   b  ", []string{"a", "b"}},
		{"", nil},
	}
	for _, c := range cases {
		got := SplitCommand(c.in)
		if strings.Join(got, "|") != strings.Join(c.want, "|") {
			t.Errorf("SplitCommand(%q) = %v，期望 %v", c.in, got, c.want)
		}
	}
}

func TestUnavailableAndEmpty(t *testing.T) {
	svc := New("", 10)
	if svc.Available() {
		t.Fatal("没配命令时不该显示可用")
	}
	if _, err := svc.Transcribe([]byte("RIFF")); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("应回 ErrUnavailable，实际 %v", err)
	}

	svc = New(`x -file {file} -result {result}`, 10)
	if _, err := svc.Transcribe(nil); !errors.Is(err, ErrEmptyAudio) {
		t.Fatalf("空音频应回 ErrEmptyAudio，实际 %v", err)
	}
}

// TestTranscribeWithFakeScript 用一段本机脚本代替语音识别器，
// 验的是"临时文件 → 命令 → 结果文件 → 文本"这条管道，不是识别准确率。
func TestTranscribeWithFakeScript(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("本机转写脚本是 PowerShell，非 Windows 上跳过")
	}
	if _, err := exec.LookPath("powershell"); err != nil {
		t.Skip("没有 powershell，跳过")
	}

	dir := t.TempDir()
	script := filepath.Join(dir, "fake-asr.ps1")
	body := `param([string]$Path, [string]$Result)
if (-not (Test-Path $Path)) { exit 2 }
[System.IO.File]::WriteAllText($Result, "这是一段转写结果", [System.Text.Encoding]::UTF8)
`
	// 带 BOM：Windows PowerShell 5.1 读无 BOM 的 UTF-8 会按 ANSI 解释，中文字符串会破坏引号配对。
	withBOM := append([]byte{0xEF, 0xBB, 0xBF}, []byte(body)...)
	if err := os.WriteFile(script, withBOM, 0o644); err != nil {
		t.Fatal(err)
	}

	svc := New(`powershell -NoProfile -ExecutionPolicy Bypass -File `+script+` -Path {file} -Result {result}`, 30)
	if !svc.Available() {
		t.Fatal("配了命令应显示可用")
	}
	text, err := svc.Transcribe([]byte("RIFF....WAVEfmt "))
	if err != nil {
		t.Fatalf("转写失败：%v", err)
	}
	if text != "这是一段转写结果" {
		t.Fatalf("结果不对：%q", text)
	}
}

// TestTranscribeFailureIsLoud 命令失败时必须报错，而不是返回空字符串——
// 空字符串会被页面当成"没听清"，而真正的原因是环境坏了。
func TestTranscribeFailureIsLoud(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("依赖 cmd 的存在")
	}
	svc := New(`cmd /c exit 3 -file {file}`, 10)
	if _, err := svc.Transcribe([]byte("RIFF")); !errors.Is(err, ErrFailed) {
		t.Fatalf("命令非零退出应回 ErrFailed，实际 %v", err)
	}
}

func TestDefaultCommandFindsBundledScript(t *testing.T) {
	// 仓库里带了一份脚本，装在 go/ 的上一级：切到模块根目录再找，模拟真实启动位置。
	t.Chdir("../..")
	cmd := DefaultCommand()
	if cmd == "" {
		t.Fatal("在 go/ 下应当找得到 ../scripts/asr_transcribe.ps1")
	}
	if !strings.Contains(cmd, "asr_transcribe.ps1") || !strings.Contains(cmd, "{file}") {
		t.Fatalf("默认命令的形状不对：%s", cmd)
	}
}
