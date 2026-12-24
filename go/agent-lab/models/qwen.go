package models

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/cloudwego/eino-ext/components/model/openai"
)

// NewQwen 通过百炼的 OpenAI 兼容接口创建模型，密钥从环境变量读取。
func NewQwen(ctx context.Context, modelName, baseURL string, timeout time.Duration) (*openai.ChatModel, error) {
	apiKey := os.Getenv("DASHSCOPE_API_KEY")
	if strings.TrimSpace(apiKey) == "" {
		return nil, fmt.Errorf("请设置 DASHSCOPE_API_KEY（百炼 API Key）")
	}
	return openai.NewChatModel(ctx, &openai.ChatModelConfig{
		APIKey:      apiKey,
		Model:       modelName,
		BaseURL:     baseURL,
		Timeout:     timeout,
		ExtraFields: map[string]any{"enable_thinking": false},
	})
}
