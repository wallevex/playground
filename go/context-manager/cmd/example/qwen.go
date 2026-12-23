package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/cloudwego/eino-ext/components/model/openai"
)

// newQwenModel 在示例入口配置百炼，摘要器只依赖 Eino 模型接口。
func newQwenModel(ctx context.Context, modelName string) (*openai.ChatModel, error) {
	apiKey := os.Getenv("DASHSCOPE_API_KEY")
	if strings.TrimSpace(apiKey) == "" {
		return nil, fmt.Errorf("请设置 DASHSCOPE_API_KEY（百炼 API Key）")
	}
	baseURL := os.Getenv("DASHSCOPE_BASE_URL")
	if baseURL == "" {
		baseURL = "https://dashscope.aliyuncs.com/compatible-mode/v1"
	}
	return openai.NewChatModel(ctx, &openai.ChatModelConfig{
		APIKey:      apiKey,
		Model:       modelName,
		BaseURL:     baseURL,
		Timeout:     60 * time.Second,
		ExtraFields: map[string]any{"enable_thinking": false},
	})
}
