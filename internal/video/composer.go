package video

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type Composer struct {
	ffmpegPath string
}

func NewComposer(projectDir string) *Composer {
	// 优先查找项目 .tools 目录
	if projectDir != "" {
		toolsPath := filepath.Join(projectDir, ".tools", "ffmpeg")
		if _, err := os.Stat(toolsPath); err == nil {
			return &Composer{ffmpegPath: toolsPath}
		}
	}
	path, _ := exec.LookPath("ffmpeg")
	if path == "" {
		path = "ffmpeg"
	}
	return &Composer{ffmpegPath: path}
}

type ComposeParams struct {
	Scenes     []SceneAsset
	BGMPath    string
	OutputPath string
	Width      int
	Height     int
	FPS        int
}

type SceneAsset struct {
	ImagePath   string
	AudioPath   string
	Subtitle    string
	DurationSec float64
	Effect      string // ken_burns, static
}

func (c *Composer) Compose(ctx context.Context, params ComposeParams) (string, error) {
	if params.Width == 0 {
		params.Width = 1080
	}
	if params.Height == 0 {
		params.Height = 1920
	}
	if params.FPS == 0 {
		params.FPS = 30
	}

	tmpDir, err := os.MkdirTemp("", "scribe-video-*")
	if err != nil {
		return "", fmt.Errorf("create tmp dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	// Step 1: 每个 scene → 视频片段
	segPaths := make([]string, 0, len(params.Scenes))
	for i, scene := range params.Scenes {
		segPath := filepath.Join(tmpDir, fmt.Sprintf("seg_%03d.mp4", i))
		if err := c.composeScene(ctx, scene, segPath, params.Width, params.Height, params.FPS); err != nil {
			return "", fmt.Errorf("compose scene %d: %w", i, err)
		}
		segPaths = append(segPaths, segPath)
	}

	// Step 2: concat 文件
	concatFile := filepath.Join(tmpDir, "concat.txt")
	var concatBuf strings.Builder
	for _, seg := range segPaths {
		concatBuf.WriteString(fmt.Sprintf("file '%s'\n", seg))
	}
	if err := os.WriteFile(concatFile, []byte(concatBuf.String()), 0o644); err != nil {
		return "", fmt.Errorf("write concat: %w", err)
	}

	// Step 3: 合并
	os.MkdirAll(filepath.Dir(params.OutputPath), 0o755)

	args := []string{"-f", "concat", "-safe", "0", "-i", concatFile}

	if params.BGMPath != "" {
		args = append(args,
			"-i", params.BGMPath,
			"-filter_complex", "[1:a]volume=0.12[bgm];[0:a][bgm]amix=inputs=2:duration=first[aout]",
			"-map", "0:v", "-map", "[aout]",
		)
	} else {
		args = append(args, "-c", "copy")
	}

	args = append(args, "-y", params.OutputPath)

	cmd := exec.CommandContext(ctx, c.ffmpegPath, args...)
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("ffmpeg concat: %w\n%s", err, string(out))
	}

	return params.OutputPath, nil
}

func (c *Composer) composeScene(ctx context.Context, scene SceneAsset, outputPath string, w, h, fps int) error {
	dur := scene.DurationSec
	if dur <= 0 {
		dur = 5.0
	}

	totalFrames := int(dur) * fps

	// Ken Burns: 缓慢缩放 1.0 → 1.12
	zoomFilter := fmt.Sprintf(
		"zoompan=z='min(zoom+0.001,1.12)':x='iw/2-(iw/zoom/2)':y='ih/2-(ih/zoom/2)':d=%d:s=%dx%d:fps=%d",
		totalFrames, w, h, fps,
	)

	args := []string{
		"-loop", "1",
		"-i", scene.ImagePath,
		"-i", scene.AudioPath,
		"-filter_complex", fmt.Sprintf(
			"[0:v]scale=%d:%d:force_original_aspect_ratio=increase,crop=%d:%d,%s,format=yuv420p[vout]",
			w+200, h+200, w, h, zoomFilter,
		),
		"-map", "[vout]",
		"-map", "1:a",
		"-c:v", "libx264", "-preset", "fast", "-crf", "23",
		"-c:a", "aac", "-b:a", "128k",
		"-t", fmt.Sprintf("%.1f", dur),
		"-shortest",
		"-y", outputPath,
	}

	cmd := exec.CommandContext(ctx, c.ffmpegPath, args...)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("ffmpeg scene: %w\n%s", err, string(out))
	}

	return nil
}

// ── ASS 字幕生成 ────────────────────────────────────────

func GenerateSubtitleASS(scenes []SceneAsset, outputPath string) error {
	var b strings.Builder

	b.WriteString("[Script Info]\nTitle: ScribeVision\nScriptType: v4.00+\nPlayResX: 1080\nPlayResY: 1920\n\n")
	b.WriteString("[V4+ Styles]\n")
	b.WriteString("Format: Name,Fontname,Fontsize,PrimaryColour,SecondaryColour,OutlineColour,BackColour,Bold,Italic,Underline,StrikeOut,ScaleX,ScaleY,Spacing,Angle,BorderStyle,Outline,Shadow,Alignment,MarginL,MarginR,MarginV,Encoding\n")
	b.WriteString("Style: Default,Noto Sans SC,52,&H00FFFFFF,&H000000FF,&H00000000,&H80000000,-1,0,0,0,100,100,0,0,1,3,1,2,40,40,80,1\n\n")
	b.WriteString("[Events]\n")
	b.WriteString("Format: Layer,Start,End,Style,Name,MarginL,MarginR,MarginV,Effect,Text\n")

	startSec := 0.0
	for _, s := range scenes {
		end := startSec + s.DurationSec
		text := wrapText(s.Subtitle, 18)
		b.WriteString(fmt.Sprintf("Dialogue: 0,%s,%s,Default,,0,0,0,,%s\n",
			fmtASS(startSec), fmtASS(end), text))
		startSec = end
	}

	return os.WriteFile(outputPath, []byte(b.String()), 0o644)
}

func fmtASS(sec float64) string {
	h := int(sec) / 3600
	m := (int(sec) % 3600) / 60
	s := int(sec) % 60
	cs := int((sec - float64(int(sec))) * 100)
	return fmt.Sprintf("%d:%02d:%02d.%02d", h, m, s, cs)
}

func wrapText(text string, maxLen int) string {
	runes := []rune(text)
	if len(runes) <= maxLen {
		return text
	}
	var lines []string
	for len(runes) > 0 {
		end := maxLen
		if end > len(runes) {
			end = len(runes)
		}
		lines = append(lines, string(runes[:end]))
		runes = runes[end:]
	}
	return strings.Join(lines, `\N`)
}
