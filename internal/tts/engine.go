package tts

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// Engine TTS 接口
type Engine interface {
	Synthesize(ctx context.Context, text string, emotion string) (filePath string, err error)
}

// ── Edge TTS (免费, 微软, 质量不错) ────────────────────
// 使用 edge-tts 命令行工具, 通过 uv 安装在项目 .venv 中
// 作为 MVP 默认方案，不需要 API key

type EdgeTTS struct {
	outputDir  string
	voice      string // 默认: zh-CN-XiaoxiaoNeural
	projectDir string // 项目根目录, 用于定位 .venv
}

func NewEdgeTTS(outputDir string, voice string, projectDir string) *EdgeTTS {
	if voice == "" {
		voice = "zh-CN-XiaoxiaoNeural"
	}
	return &EdgeTTS{outputDir: outputDir, voice: voice, projectDir: projectDir}
}

// edgeTTSBin 查找 edge-tts 可执行文件
// 优先查找项目 .venv, 其次尝试系统 PATH
func (e *EdgeTTS) edgeTTSBin() string {
	// 优先: 项目虚拟环境
	if e.projectDir != "" {
		venvBin := filepath.Join(e.projectDir, ".venv", "bin", "edge-tts")
		if _, err := os.Stat(venvBin); err == nil {
			return venvBin
		}
	}
	// 从可执行文件位置推断项目根目录
	if exe, err := os.Executable(); err == nil {
		projRoot := filepath.Dir(filepath.Dir(exe)) // bin/../
		venvBin := filepath.Join(projRoot, ".venv", "bin", "edge-tts")
		if _, err := os.Stat(venvBin); err == nil {
			return venvBin
		}
	}
	// 兜底: 系统 PATH
	return "edge-tts"
}

// emotionToVoice 根据情绪选择合适的音色
func (e *EdgeTTS) emotionToVoice(emotion string) string {
	switch emotion {
	case "epic", "angry", "tense":
		return "zh-CN-YunxiNeural" // 男声，偏激昂
	case "sad", "melancholic":
		return "zh-CN-XiaoyiNeural" // 女声，偏温柔
	case "happy", "romantic":
		return "zh-CN-XiaoxiaoNeural" // 女声，偏活泼
	default:
		return e.voice
	}
}

func (e *EdgeTTS) Synthesize(ctx context.Context, text string, emotion string) (string, error) {
	os.MkdirAll(e.outputDir, 0o755)

	filename := fmt.Sprintf("tts_%d.mp3", time.Now().UnixNano())
	outPath := filepath.Join(e.outputDir, filename)

	voice := e.emotionToVoice(emotion)
	bin := e.edgeTTSBin()

	// 调用 edge-tts CLI
	cmd := exec.CommandContext(ctx, bin,
		"--voice", voice,
		"--text", text,
		"--write-media", outPath,
	)

	output, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("edge-tts failed (bin=%s): %w\noutput: %s", bin, err, string(output))
	}

	// 验证文件存在且有内容
	info, err := os.Stat(outPath)
	if err != nil || info.Size() < 100 {
		return "", fmt.Errorf("tts output file invalid: %s", outPath)
	}

	return outPath, nil
}

// ── Volcano TTS (火山引擎, 需要 API key) ────────────────

type VolcanoTTS struct {
	appID     string
	token     string
	voice     string
	outputDir string
}

func NewVolcanoTTS(appID, token, voice, outputDir string) *VolcanoTTS {
	return &VolcanoTTS{
		appID:     appID,
		token:     token,
		voice:     voice,
		outputDir: outputDir,
	}
}

func (v *VolcanoTTS) Synthesize(ctx context.Context, text string, emotion string) (string, error) {
	// TODO: 接入火山引擎 TTS WebSocket/REST API
	// https://www.volcengine.com/docs/6561/79823
	return "", fmt.Errorf("volcano tts: not yet implemented, use edge-tts for now")
}
