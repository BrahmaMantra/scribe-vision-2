package douyin

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
)

const (
	baseURL    = "https://open.douyin.com"
	authURL    = "https://open.douyin.com/platform/oauth/connect"
	tokenURL   = baseURL + "/oauth/access_token/"
	uploadURL  = baseURL + "/api/douyin/v1/video/upload_video/"
	publishURL = baseURL + "/api/douyin/v1/video/publish_video/"
)

type Client struct {
	clientKey    string
	clientSecret string
	redirectURI  string
	httpClient   *http.Client

	AccessToken  string
	RefreshToken string
	OpenID       string
}

func NewClient(clientKey, clientSecret, redirectURI string) *Client {
	return &Client{
		clientKey:    clientKey,
		clientSecret: clientSecret,
		redirectURI:  redirectURI,
		httpClient:   &http.Client{},
	}
}

// GetAuthURL 生成 OAuth 授权链接
func (c *Client) GetAuthURL(scope string) string {
	return fmt.Sprintf(
		"%s?client_key=%s&response_type=code&scope=%s&redirect_uri=%s",
		authURL, c.clientKey, scope, c.redirectURI,
	)
}

// ExchangeToken 用授权码换 access_token
func (c *Client) ExchangeToken(ctx context.Context, code string) error {
	body := map[string]string{
		"client_key":    c.clientKey,
		"client_secret": c.clientSecret,
		"code":          code,
		"grant_type":    "authorization_code",
	}

	resp, err := c.postJSON(ctx, tokenURL, body)
	if err != nil {
		return fmt.Errorf("exchange token: %w", err)
	}

	data, ok := resp["data"].(map[string]interface{})
	if !ok {
		return fmt.Errorf("unexpected token response: %v", resp)
	}

	if v, ok := data["access_token"].(string); ok {
		c.AccessToken = v
	}
	if v, ok := data["refresh_token"].(string); ok {
		c.RefreshToken = v
	}
	if v, ok := data["open_id"].(string); ok {
		c.OpenID = v
	}

	return nil
}

// UploadVideo 上传视频，返回 video_id
func (c *Client) UploadVideo(ctx context.Context, videoPath string) (string, error) {
	file, err := os.Open(videoPath)
	if err != nil {
		return "", fmt.Errorf("open video: %w", err)
	}
	defer file.Close()

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)

	part, err := writer.CreateFormFile("video", filepath.Base(videoPath))
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(part, file); err != nil {
		return "", err
	}
	writer.Close()

	url := fmt.Sprintf("%s?open_id=%s", uploadURL, c.OpenID)
	req, _ := http.NewRequestWithContext(ctx, "POST", url, body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("access-token", c.AccessToken)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("upload: %w", err)
	}
	defer resp.Body.Close()

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)

	data, _ := result["data"].(map[string]interface{})
	video, _ := data["video"].(map[string]interface{})
	videoID, ok := video["video_id"].(string)
	if !ok {
		return "", fmt.Errorf("no video_id in response: %v", result)
	}

	return videoID, nil
}

// PublishVideo 发布视频
func (c *Client) PublishVideo(ctx context.Context, videoID, title string, tags []string) error {
	tagText := ""
	for _, tag := range tags {
		tagText += fmt.Sprintf(" #%s", tag)
	}

	reqBody := map[string]interface{}{
		"video_id": videoID,
		"text":     title + tagText,
	}

	url := fmt.Sprintf("%s?open_id=%s", publishURL, c.OpenID)
	jsonData, _ := json.Marshal(reqBody)

	req, _ := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(jsonData))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("access-token", c.AccessToken)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("publish: %w", err)
	}
	defer resp.Body.Close()

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)

	if extra, ok := result["extra"].(map[string]interface{}); ok {
		if code, ok := extra["error_code"].(float64); ok && code != 0 {
			return fmt.Errorf("publish error %v: %v", code, extra["description"])
		}
	}

	return nil
}

// UploadAndPublish 一步到位
func (c *Client) UploadAndPublish(ctx context.Context, videoPath, title string, tags []string) error {
	videoID, err := c.UploadVideo(ctx, videoPath)
	if err != nil {
		return err
	}
	return c.PublishVideo(ctx, videoID, title, tags)
}

func (c *Client) postJSON(ctx context.Context, url string, body interface{}) (map[string]interface{}, error) {
	jsonData, _ := json.Marshal(body)
	req, _ := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(jsonData))
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	return result, nil
}
