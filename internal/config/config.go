package config

import (
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

type Config struct {
	Server  ServerConfig  `yaml:"server"`
	LLM     LLMConfig     `yaml:"llm"`
	Imagery ImageryConfig `yaml:"imagery"`
	TTS     TTSConfig     `yaml:"tts"`
	Douyin  DouyinConfig  `yaml:"douyin"`
	Data    DataConfig    `yaml:"data"`
}

type ServerConfig struct {
	Port int    `yaml:"port"`
	Host string `yaml:"host"`
}

type LLMConfig struct {
	Provider string `yaml:"provider"` // minimax, openai, deepseek, doubao
	BaseURL  string `yaml:"base_url"`
	APIKey   string `yaml:"api_key"`
	Model    string `yaml:"model"`
}

type ImageryConfig struct {
	Provider string `yaml:"provider"` // flux, jimeng
	BaseURL  string `yaml:"base_url"`
	APIKey   string `yaml:"api_key"`
	Style    string `yaml:"style"`    // anime, realistic, chinese_painting
}

type TTSConfig struct {
	Provider string `yaml:"provider"` // volcano, edge
	AppID    string `yaml:"app_id"`
	Token    string `yaml:"token"`
	Voice    string `yaml:"voice"`
}

type DouyinConfig struct {
	ClientKey    string `yaml:"client_key"`
	ClientSecret string `yaml:"client_secret"`
	RedirectURI  string `yaml:"redirect_uri"`
	AccessToken  string `yaml:"-"`
	RefreshToken string `yaml:"-"`
	OpenID       string `yaml:"-"`
}

type DataConfig struct {
	DBPath  string `yaml:"db_path"`
	DataDir string `yaml:"data_dir"`
}

func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}

	expanded := os.ExpandEnv(string(data))

	cfg := &Config{
		Server: ServerConfig{Port: 8080, Host: "0.0.0.0"},
		Data:   DataConfig{DBPath: "data/scribe.db", DataDir: "data"},
	}

	if err := yaml.Unmarshal([]byte(expanded), cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}

	return cfg, nil
}
