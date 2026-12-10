package llm

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"

	"github.com/sashabaranov/go-openai"
)

// OpenAILLM implementa LLM usando el SDK compatible con OpenAI/Groq.
type OpenAILLM struct {
	client        *openai.Client
	whisperClient *openai.Client // cliente exclusivo para Whisper (puede ser nil → usa client)
	model         string
	visionModel   string
}

// NewOpenAILLM crea un LLM compatible con OpenAI. whisperClient puede ser nil;
// en ese caso Transcribe usa el mismo client principal.
func NewOpenAILLM(client *openai.Client, model, visionModel string, whisperClient *openai.Client) *OpenAILLM {
	return &OpenAILLM{client: client, whisperClient: whisperClient, model: model, visionModel: visionModel}
}

// Transcribe envía el audio OGG de WhatsApp al endpoint Whisper.
// Usa whisperClient si está configurado (ej: Groq cuando el cliente principal es OpenRouter).
func (o *OpenAILLM) Transcribe(ctx context.Context, audioData []byte) (string, error) {
	c := o.client
	if o.whisperClient != nil {
		c = o.whisperClient
	}
	req := openai.AudioRequest{
		Model:    "whisper-large-v3-turbo",
		Reader:   bytes.NewReader(audioData),
		FilePath: "voice_note.ogg",
		Format:   openai.AudioResponseFormatText,
	}
	resp, err := c.CreateTranscription(ctx, req)
	if err != nil {
		return "", fmt.Errorf("openai transcription: %w", err)
	}
	return resp.Text, nil
}

// AnalyzeImage envía una imagen al endpoint de visión compatible con OpenAI.
// El modelo se configura via OPENAI_VISION_MODEL (default: meta-llama/llama-4-scout-17b-16e-instruct).
func (o *OpenAILLM) AnalyzeImage(ctx context.Context, imageData []byte, mimeType, prompt string) (string, error) {
	if mimeType == "" {
		mimeType = "image/jpeg"
	}
	dataURL := fmt.Sprintf("data:%s;base64,%s", mimeType, base64.StdEncoding.EncodeToString(imageData))
	req := openai.ChatCompletionRequest{
		Model: o.visionModel,
		Messages: []openai.ChatCompletionMessage{
			{
				Role: openai.ChatMessageRoleUser,
				MultiContent: []openai.ChatMessagePart{
					{
						Type:     openai.ChatMessagePartTypeImageURL,
						ImageURL: &openai.ChatMessageImageURL{URL: dataURL},
					},
					{Type: openai.ChatMessagePartTypeText, Text: prompt},
				},
			},
		},
		Temperature: 0.1,
	}
	resp, err := o.client.CreateChatCompletion(ctx, req)
	if err != nil {
		return "", fmt.Errorf("openai vision: %w", err)
	}
	if len(resp.Choices) == 0 {
		return "", fmt.Errorf("openai vision: 0 choices")
	}
	return resp.Choices[0].Message.Content, nil
}
