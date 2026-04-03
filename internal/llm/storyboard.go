package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/sashabaranov/go-openai"
)

// Client wraps an OpenAI-compatible LLM API (MiniMax / DeepSeek / GPT-4o)
type Client struct {
	client *openai.Client
	model  string
	apiKey string
}

func NewClient(baseURL, apiKey, model string) *Client {
	apiKey = strings.TrimSpace(apiKey)
	apiKey = strings.TrimPrefix(apiKey, "Bearer ")
	apiKey = strings.TrimSpace(apiKey)

	config := openai.DefaultConfig(apiKey)
	if baseURL != "" {
		config.BaseURL = baseURL
	}
	return &Client{
		client: openai.NewClientWithConfig(config),
		model:  model,
		apiKey: apiKey,
	}
}

// ── Storyboard Generation ───────────────────────────────

const storyboardSystemPrompt = `你是一个专业的短视频分镜编剧。你的任务是将小说章节内容转化为适合抖音短视频的分镜脚本。

要求：
1. 提取 8-12 个关键场景，每个场景 3-8 秒
2. 总时长控制在 60-90 秒
3. 每个场景需要：
   - narration: 精炼的旁白文案（口语化、有代入感、像在给朋友讲故事）
   - image_prompt: 英文的文生图 prompt（详细描述画面构图、光影、人物动作、风格）
   - duration_sec: 画面持续秒数
   - emotion: 情绪标签 (calm/tense/sad/angry/happy/epic/romantic/mysterious)
4. 提取所有重要角色的外貌描述，保持一致性
5. 最后一个场景必须留悬念钩子（引导"关注看下集"）
6. image_prompt 中涉及角色时，必须引用 characters 中对应的 appearance 描述

风格要求：
- image_prompt 统一使用 anime/动漫风格，竖屏 9:16 构图
- 旁白要口语化，有节奏感

输出严格 JSON 格式，不要 markdown 代码块包裹。`

const storyboardUserTemplate = `请将以下小说章节转为分镜脚本：

【章节标题】%s
【章节内容】
%s

输出 JSON 结构：
{
  "title": "视频标题(吸引人的，带悬念的)",
  "scenes": [
    {
      "scene_id": 1,
      "narration": "旁白文案",
      "image_prompt": "English prompt for image generation, anime style, 9:16 portrait...",
      "duration_sec": 5,
      "emotion": "calm"
    }
  ],
  "characters": [
    {
      "name": "角色名",
      "appearance": "English appearance desc for consistent image generation across scenes"
    }
  ]
}`

type Storyboard struct {
	Title      string      `json:"title"`
	Scenes     []Scene     `json:"scenes"`
	Characters []Character `json:"characters"`
}

type Scene struct {
	SceneID     int    `json:"scene_id"`
	Narration   string `json:"narration"`
	ImagePrompt string `json:"image_prompt"`
	DurationSec int    `json:"duration_sec"`
	Emotion     string `json:"emotion"`
}

type Character struct {
	Name       string `json:"name"`
	Appearance string `json:"appearance"`
}

// GenerateStoryboard calls MiniMax / any OpenAI-compatible LLM
func (c *Client) GenerateStoryboard(ctx context.Context, chapterTitle, chapterContent string) (*Storyboard, error) {
	if strings.TrimSpace(c.apiKey) == "" {
		return nil, fmt.Errorf("LLM API Key 为空：请在 configs/config.yaml 设置 llm.api_key，或在环境变量中提供 LLM_API_KEY/OPENAI_API_KEY/MINIMAX_API_KEY")
	}

	content := chapterContent
	if len([]rune(content)) > 8000 {
		runes := []rune(content)
		content = string(runes[:8000]) + "\n\n[...内容已截断]"
	}

	resp, err := c.client.CreateChatCompletion(ctx, openai.ChatCompletionRequest{
		Model: c.model,
		Messages: []openai.ChatCompletionMessage{
			{Role: openai.ChatMessageRoleSystem, Content: storyboardSystemPrompt},
			{Role: openai.ChatMessageRoleUser, Content: fmt.Sprintf(storyboardUserTemplate, chapterTitle, content)},
		},
		Temperature: 0.7,
		MaxTokens:   4096,
		ResponseFormat: &openai.ChatCompletionResponseFormat{
			Type: openai.ChatCompletionResponseFormatTypeJSONObject,
		},
	})
	if err != nil {
		return nil, fmt.Errorf("llm call: %w", err)
	}

	if len(resp.Choices) == 0 {
		return nil, fmt.Errorf("empty llm response")
	}

	raw := resp.Choices[0].Message.Content

	var result Storyboard
	if err := json.Unmarshal([]byte(raw), &result); err != nil {
		// 尝试提取 JSON (有些模型会包裹在 markdown 代码块里)
		cleaned := extractJSON(raw)
		if err2 := json.Unmarshal([]byte(cleaned), &result); err2 != nil {
			return nil, fmt.Errorf("parse storyboard json: %w (raw prefix: %.200s)", err, raw)
		}
	}

	if len(result.Scenes) == 0 {
		return nil, fmt.Errorf("storyboard has no scenes")
	}

	return &result, nil
}

// extractJSON 尝试从可能被 markdown 包裹的文本中提取 JSON
func extractJSON(s string) string {
	// 找第一个 { 和最后一个 }
	start := -1
	end := -1
	for i, c := range s {
		if c == '{' {
			start = i
			break
		}
	}
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == '}' {
			end = i
			break
		}
	}
	if start >= 0 && end > start {
		return s[start : end+1]
	}
	return s
}
