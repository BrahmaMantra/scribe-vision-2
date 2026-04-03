package imagery

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Generator 文生图接口
type Generator interface {
	Generate(ctx context.Context, prompt string, style string) (filePath string, err error)
}

// ── MiniMax Image Generator (hailuo) ────────────────────
// MiniMax 也有文生图能力，用 OpenAI 兼容的 images/generations 接口

type MiniMaxImageGen struct {
	baseURL    string
	apiKey     string
	outputDir  string
	httpClient *http.Client
}

func NewMiniMaxImageGen(baseURL, apiKey, outputDir string) *MiniMaxImageGen {
	return &MiniMaxImageGen{
		baseURL:    baseURL,
		apiKey:     apiKey,
		outputDir:  outputDir,
		httpClient: &http.Client{Timeout: 120 * time.Second},
	}
}

func (g *MiniMaxImageGen) Generate(ctx context.Context, prompt string, style string) (string, error) {
	styledPrompt := prompt
	if style == "anime" {
		styledPrompt = "anime style, high quality illustration, " + prompt
	}

	// MiniMax 的 OpenAI 兼容 images/generations 并不总是可用；
	// 这里使用其原生接口 /image_generation。
	reqBody := map[string]interface{}{
		"model":  "image-01",
		"prompt": styledPrompt,
	}

	jsonData, _ := json.Marshal(reqBody)
	url := strings.TrimRight(g.baseURL, "/") + "/image_generation"

	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(jsonData))
	if err != nil {
		return "", fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+g.apiKey)

	resp, err := g.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("image gen request: %w", err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("image gen error %d: %s", resp.StatusCode, string(body))
	}

	var result struct {
		ID       string `json:"id"`
		Data     struct {
			ImageURLs []string `json:"image_urls"`
		} `json:"data"`
		BaseResp struct {
			StatusCode int    `json:"status_code"`
			StatusMsg  string `json:"status_msg"`
		} `json:"base_resp"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return "", fmt.Errorf("parse image response: %w", err)
	}
	if result.BaseResp.StatusCode != 0 {
		return "", fmt.Errorf("image gen failed: %s (%d)", result.BaseResp.StatusMsg, result.BaseResp.StatusCode)
	}
	if len(result.Data.ImageURLs) == 0 {
		return "", fmt.Errorf("no image generated")
	}

	// 下载图片
	return g.downloadImage(ctx, result.Data.ImageURLs[0])
}

func (g *MiniMaxImageGen) downloadImage(ctx context.Context, imgURL string) (string, error) {
	req, _ := http.NewRequestWithContext(ctx, "GET", imgURL, nil)
	resp, err := g.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("download image: %w", err)
	}
	defer resp.Body.Close()

	filename := fmt.Sprintf("img_%d.png", time.Now().UnixNano())
	filePath := filepath.Join(g.outputDir, filename)
	os.MkdirAll(g.outputDir, 0o755)

	f, err := os.Create(filePath)
	if err != nil {
		return "", fmt.Errorf("create file: %w", err)
	}
	defer f.Close()

	if _, err := io.Copy(f, resp.Body); err != nil {
		return "", fmt.Errorf("save image: %w", err)
	}

	return filePath, nil
}

// ── Placeholder: 即梦 / FLUX (TODO) ────────────────────

type JimengImageGen struct {
	baseURL   string
	apiKey    string
	outputDir string
}

func NewJimengImageGen(baseURL, apiKey, outputDir string) *JimengImageGen {
	return &JimengImageGen{baseURL: baseURL, apiKey: apiKey, outputDir: outputDir}
}

func (g *JimengImageGen) Generate(ctx context.Context, prompt string, style string) (string, error) {
	return "", fmt.Errorf("jimeng image gen: not yet implemented")
}
