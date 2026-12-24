package ai

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"damask/server/internal/transform"
)

const openRouterDefaultBaseURL = "https://openrouter.ai/api/v1"

const (
	openRouterTimeout           = 120 * time.Second
	openRouterDescribeTimeout   = 60 * time.Second
	openRouterTranscribeTimeout = 60 * time.Second
	openRouterTagTextTimeout    = 60 * time.Second
	openRouterReferer           = "https://damask.studio"
	openRouterTitle             = "Damask"

	modImage = "image"
	modText  = "text"

	describeMaxTokens = 1024
	tagTextMaxTokens  = 512
	// generateJSONMaxTokens leaves room for reasoning tokens on thinking models.
	generateJSONMaxTokens = 4096
)

type openRouterProvider struct {
	apiKey          string
	keySource       KeySource
	defaultBgModel  string
	defaultI2IModel string
	baseURL         string
	httpClient      *http.Client
}

// NewOpenRouterProvider returns a Provider backed by OpenRouter.
// Pass apiKey="" and keySource="none" when not configured.
func NewOpenRouterProvider(apiKey string, keySource KeySource, defaultBgModel, defaultI2IModel string) Provider {
	return &openRouterProvider{
		apiKey:          apiKey,
		keySource:       keySource,
		defaultBgModel:  defaultBgModel,
		defaultI2IModel: defaultI2IModel,
		baseURL:         openRouterDefaultBaseURL,
		httpClient:      &http.Client{Timeout: openRouterTimeout},
	}
}

// NewOpenRouterProviderForTest constructs an openRouterProvider with a custom base URL,
// allowing tests to point at a local [httptest.Server] without a package-level mutable var.
func NewOpenRouterProviderForTest(
	apiKey string,
	keySource KeySource,
	defaultBgModel, defaultI2IModel, baseURL string,
) Provider {
	p := NewOpenRouterProvider(apiKey, keySource, defaultBgModel, defaultI2IModel).(*openRouterProvider) //nolint:errcheck // tests
	p.baseURL = baseURL
	return p
}

// NewOpenRouterClient returns a bare openRouterProvider usable for vision API calls.
// Use this when you need DescribeImage directly (not via the Provider interface).
//
//nolint:revive // intentionally returns the concrete type so callers can call DescribeImage
func NewOpenRouterClient(apiKey string) *openRouterProvider {
	return &openRouterProvider{
		apiKey:     apiKey,
		keySource:  SourceWorkspace,
		baseURL:    openRouterDefaultBaseURL,
		httpClient: &http.Client{Timeout: openRouterTimeout},
	}
}

func (p *openRouterProvider) ID() ProviderID       { return ProviderOpenRouter }
func (p *openRouterProvider) IsConfigured() bool   { return p.apiKey != "" }
func (p *openRouterProvider) KeySource() KeySource { return p.keySource }
func (p *openRouterProvider) Capabilities() Capability {
	return CapBgRemove | CapImageToImage | CapImageDescription | CapVisionTag | CapTextTag |
		CapAudioTranscription | CapTextGeneration
}

const bgRemovePrompt = "Remove the background from this image. Return only the foreground on a transparent background."

func (p *openRouterProvider) BgRemove(ctx context.Context, imageData []byte, model string) ([]byte, error) {
	if model == "" {
		model = p.defaultBgModel
	}
	return p.editImage(ctx, imageData, model, bgRemovePrompt)
}

func (p *openRouterProvider) Transform(ctx context.Context, imageData []byte, prompt, model string) ([]byte, error) {
	if strings.TrimSpace(prompt) == "" {
		return nil, errors.New("ai/openrouter: prompt is required")
	}
	if model == "" {
		model = p.defaultI2IModel
	}
	return p.editImage(ctx, imageData, model, prompt)
}

func (p *openRouterProvider) ListModels(ctx context.Context) ([]Model, error) {
	const cacheKey = string(ProviderOpenRouter)
	if cached, ok := modelCache.Get(cacheKey); ok {
		return cached, nil
	}
	listCtx, cancel := context.WithTimeout(ctx, fetchModelsTimeout)
	defer cancel()
	models, err := fetchOpenRouterModels(listCtx, p.apiKey, p.baseURL, p.httpClient)
	if err != nil {
		return nil, err
	}
	modelCache.Set(cacheKey, models, 0)
	return models, nil
}

func (p *openRouterProvider) ValidateKey(ctx context.Context) error {
	valCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(valCtx, http.MethodGet, p.baseURL+"/auth/key", nil)
	if err != nil {
		return fmt.Errorf("openrouter: validate key: %w", err)
	}
	p.setHeaders(req)

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("openrouter: validate key: %w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return ErrInvalidKey
	}
	if resp.StatusCode >= http.StatusBadRequest {
		return fmt.Errorf("openrouter: validate key: %w: status %d", ErrAPIError, resp.StatusCode)
	}
	return nil
}

type orChatResponse struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
			Images  []struct {
				Type     string `json:"type"`
				ImageURL struct {
					URL string `json:"url"`
				} `json:"image_url"`
			} `json:"images"`
		} `json:"message"`
	} `json:"choices"`
}

type orErrorResponse struct {
	Error struct {
		Message string `json:"message"`
		Code    int    `json:"code"`
	} `json:"error"`
}

var (
	ErrDescribeImageAPIError  = errors.New("openrouter: describe image API returned non-2xx")
	ErrDescribeImageNoContent = errors.New("openrouter: describe image response has no choices")
)

// DescribeImage sends imageData to the OpenRouter chat completions API using
// the given vision model and prompt. Returns the model's text response.
func (p *openRouterProvider) DescribeImage(
	ctx context.Context,
	model, prompt string,
	imageData []byte,
	mimeType string,
) (string, error) {
	if strings.TrimSpace(p.apiKey) == "" {
		return "", errors.New("ai/openrouter: API key not configured")
	}

	ctx, span := startGenAISpan(ctx, "describe-image", model, prompt)

	descCtx, cancel := context.WithTimeout(ctx, openRouterDescribeTimeout)
	defer cancel()

	dataURL := "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(imageData)

	//nolint:goconst // JSON map keys shared with otel.go; extracting constants for these would add noise without benefit
	payload, err := json.Marshal(map[string]any{
		"model":      model,
		"max_tokens": describeMaxTokens,
		"messages": []map[string]any{
			{
				"role": "user",
				"content": []map[string]any{
					{"type": "image_url", "image_url": map[string]string{"url": dataURL}},
					{"type": "text", "text": prompt},
				},
			},
		},
	})
	if err != nil {
		endGenAISpan(span, model, 0, err)
		return "", fmt.Errorf("ai/openrouter: encode describe request: %w", err)
	}

	req, err := http.NewRequestWithContext(
		descCtx,
		http.MethodPost,
		p.baseURL+"/chat/completions",
		bytes.NewReader(payload),
	)
	if err != nil {
		endGenAISpan(span, model, 0, err)
		return "", fmt.Errorf("ai/openrouter: build describe request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	p.setHeaders(req)

	resp, err := p.httpClient.Do(req)
	if err != nil {
		endGenAISpan(span, model, 0, err)
		return "", fmt.Errorf("ai/openrouter: describe request failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		endGenAISpan(span, model, 0, err)
		return "", fmt.Errorf("ai/openrouter: read describe response: %w", err)
	}

	if resp.StatusCode >= http.StatusBadRequest {
		apiErr := fmt.Errorf("%w: status=%d body=%s", ErrDescribeImageAPIError, resp.StatusCode, body)
		endGenAISpan(span, model, 0, apiErr)
		return "", apiErr
	}

	var chatResp struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err = json.Unmarshal(body, &chatResp); err != nil {
		endGenAISpan(span, model, 0, err)
		return "", fmt.Errorf("ai/openrouter: decode describe response: %w", err)
	}
	if len(chatResp.Choices) == 0 {
		endGenAISpan(span, model, 0, ErrDescribeImageNoContent)
		return "", ErrDescribeImageNoContent
	}
	endGenAISpan(span, model, 0, nil)
	return chatResp.Choices[0].Message.Content, nil
}

var (
	ErrTranscribeAudioAPIError = errors.New("openrouter: transcribe audio API returned non-2xx")
	ErrTagTextAPIError         = errors.New("openrouter: tag text API returned non-2xx")
	ErrTagTextNoContent        = errors.New("openrouter: tag text response has no choices")
	ErrGenerateJSONAPIError    = errors.New("openrouter: generate JSON API returned non-2xx")
	ErrGenerateJSONNoContent   = errors.New("openrouter: generate JSON response has no choices")
)

// TranscribeAudio sends audioData to the OpenRouter speech-to-text endpoint
// using the given model. format is a short audio format hint (e.g. "mp3", "wav").
// Returns the transcript text.
func (p *openRouterProvider) TranscribeAudio(
	ctx context.Context,
	model string,
	audioData []byte,
	format string,
) (string, error) {
	if strings.TrimSpace(p.apiKey) == "" {
		return "", errors.New("ai/openrouter: API key not configured")
	}

	ctx, span := startGenAISpan(ctx, "transcribe-audio", model, "")

	transcribeCtx, cancel := context.WithTimeout(ctx, openRouterTranscribeTimeout)
	defer cancel()

	payload, err := json.Marshal(map[string]any{
		"model": model,
		"input_audio": map[string]string{
			"data":   base64.StdEncoding.EncodeToString(audioData),
			"format": format,
		},
	})
	if err != nil {
		endGenAISpan(span, model, 0, err)
		return "", fmt.Errorf("ai/openrouter: encode transcribe request: %w", err)
	}

	req, err := http.NewRequestWithContext(
		transcribeCtx,
		http.MethodPost,
		p.baseURL+"/audio/transcriptions",
		bytes.NewReader(payload),
	)
	if err != nil {
		endGenAISpan(span, model, 0, err)
		return "", fmt.Errorf("ai/openrouter: build transcribe request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	p.setHeaders(req)

	resp, err := p.httpClient.Do(req)
	if err != nil {
		endGenAISpan(span, model, 0, err)
		return "", fmt.Errorf("ai/openrouter: transcribe request failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		endGenAISpan(span, model, 0, err)
		return "", fmt.Errorf("ai/openrouter: read transcribe response: %w", err)
	}

	if resp.StatusCode >= http.StatusBadRequest {
		apiErr := fmt.Errorf("%w: status=%d body=%s", ErrTranscribeAudioAPIError, resp.StatusCode, body)
		endGenAISpan(span, model, 0, apiErr)
		return "", apiErr
	}

	var transcribeResp struct {
		Text string `json:"text"`
	}
	if err = json.Unmarshal(body, &transcribeResp); err != nil {
		endGenAISpan(span, model, 0, err)
		return "", fmt.Errorf("ai/openrouter: decode transcribe response: %w", err)
	}
	endGenAISpan(span, model, 0, nil)
	return transcribeResp.Text, nil
}

// TagText sends a text-only prompt to the OpenRouter chat completions API
// using the given model. Returns the model's text response.
func (p *openRouterProvider) TagText(ctx context.Context, model, prompt string) (string, error) {
	return p.chatText(ctx, chatTextRequest{
		operation: "tag-text",
		model:     model,
		messages:  []map[string]any{{"role": "user", "content": prompt}},
		maxTokens: tagTextMaxTokens,
		errAPI:    ErrTagTextAPIError,
		errEmpty:  ErrTagTextNoContent,
	})
}

// GenerateJSON sends system instructions and a user prompt to the OpenRouter
// chat completions API in JSON mode and returns the raw content, which the
// caller must still parse and validate.
func (p *openRouterProvider) GenerateJSON(ctx context.Context, model, system, prompt string) (string, error) {
	return p.chatText(ctx, chatTextRequest{
		operation: "generate-json",
		model:     model,
		messages: []map[string]any{
			{"role": "system", "content": system},
			{"role": "user", "content": prompt},
		},
		maxTokens: generateJSONMaxTokens,
		jsonMode:  true,
		errAPI:    ErrGenerateJSONAPIError,
		errEmpty:  ErrGenerateJSONNoContent,
	})
}

// chatTextRequest is a text-only chat completion call.
type chatTextRequest struct {
	operation string // span name suffix
	model     string
	messages  []map[string]any
	maxTokens int
	jsonMode  bool  // ask for a single JSON object (response_format json_object)
	errAPI    error // wrapped on non-2xx responses
	errEmpty  error // returned when the response has no choices
}

func (p *openRouterProvider) chatText(ctx context.Context, r chatTextRequest) (string, error) {
	if strings.TrimSpace(p.apiKey) == "" {
		return "", errors.New("ai/openrouter: API key not configured")
	}

	lastPrompt, _ := r.messages[len(r.messages)-1]["content"].(string)
	ctx, span := startGenAISpan(ctx, r.operation, r.model, lastPrompt)

	chatCtx, cancel := context.WithTimeout(ctx, openRouterTagTextTimeout)
	defer cancel()

	body := map[string]any{
		"model":      r.model,
		"max_tokens": r.maxTokens,
		"messages":   r.messages,
	}
	if r.jsonMode {
		body["response_format"] = map[string]string{"type": "json_object"}
	}
	payload, err := json.Marshal(body)
	if err != nil {
		endGenAISpan(span, r.model, 0, err)
		return "", fmt.Errorf("ai/openrouter: encode %s request: %w", r.operation, err)
	}

	req, err := http.NewRequestWithContext(
		chatCtx,
		http.MethodPost,
		p.baseURL+"/chat/completions",
		bytes.NewReader(payload),
	)
	if err != nil {
		endGenAISpan(span, r.model, 0, err)
		return "", fmt.Errorf("ai/openrouter: build %s request: %w", r.operation, err)
	}
	req.Header.Set("Content-Type", "application/json")
	p.setHeaders(req)

	resp, err := p.httpClient.Do(req)
	if err != nil {
		endGenAISpan(span, r.model, 0, err)
		return "", fmt.Errorf("ai/openrouter: %s request failed: %w", r.operation, err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		endGenAISpan(span, r.model, 0, err)
		return "", fmt.Errorf("ai/openrouter: read %s response: %w", r.operation, err)
	}

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		apiErr := fmt.Errorf("%w: status=%d body=%s", r.errAPI, resp.StatusCode, respBody)
		endGenAISpan(span, r.model, 0, apiErr)
		return "", apiErr
	}

	var chatResp struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err = json.Unmarshal(respBody, &chatResp); err != nil {
		endGenAISpan(span, r.model, 0, err)
		return "", fmt.Errorf("ai/openrouter: decode %s response: %w", r.operation, err)
	}
	if len(chatResp.Choices) == 0 {
		endGenAISpan(span, r.model, 0, r.errEmpty)
		return "", r.errEmpty
	}
	endGenAISpan(span, r.model, 0, nil)
	return chatResp.Choices[0].Message.Content, nil
}

func (p *openRouterProvider) editImage(ctx context.Context, imageData []byte, model, prompt string) ([]byte, error) {
	if strings.TrimSpace(p.apiKey) == "" {
		return nil, errors.New("ai/openrouter: API key not configured")
	}

	_, contentType, err := detectImageFormat(imageData)
	if err != nil {
		return nil, err
	}

	dataURL := "data:" + contentType + ";base64," + base64.StdEncoding.EncodeToString(imageData)

	payload, err := json.Marshal(map[string]any{
		"model":      model,
		"modalities": []string{"image"},
		"messages": []map[string]any{
			{
				"role": "user",
				"content": []map[string]any{
					{"type": "text", "text": prompt},
					{"type": "image_url", "image_url": map[string]string{"url": dataURL}},
				},
			},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("ai/openrouter: encode request: %w", err)
	}

	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		p.baseURL+"/chat/completions",
		bytes.NewReader(payload),
	)
	if err != nil {
		return nil, fmt.Errorf("ai/openrouter: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	p.setHeaders(req)

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("ai/openrouter: request failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("ai/openrouter: read response: %w", err)
	}

	if resp.StatusCode >= http.StatusBadRequest {
		var errResp orErrorResponse
		if jsonErr := json.Unmarshal(body, &errResp); jsonErr == nil && errResp.Error.Message != "" {
			return nil, fmt.Errorf("ai/openrouter: API error %d: %s", resp.StatusCode, errResp.Error.Message)
		}
		return nil, fmt.Errorf("ai/openrouter: API error %d", resp.StatusCode)
	}

	var chatResp orChatResponse
	if err = json.Unmarshal(body, &chatResp); err != nil {
		return nil, fmt.Errorf("ai/openrouter: decode response: %w", err)
	}
	if len(chatResp.Choices) == 0 {
		return nil, errors.New("ai/openrouter: empty response")
	}

	msg := chatResp.Choices[0].Message
	if len(msg.Images) == 0 {
		return nil, errors.New("ai/openrouter: response contains no images")
	}
	dataURLResp := msg.Images[0].ImageURL.URL
	// strip data:<mime>;base64, prefix
	_, after, ok := strings.Cut(dataURLResp, ";base64,")
	if !ok {
		return nil, errors.New("ai/openrouter: unexpected image URL format in response")
	}
	decoded, err := base64.StdEncoding.DecodeString(after)
	if err != nil {
		return nil, fmt.Errorf("ai/openrouter: decode image: %w", err)
	}
	return decoded, nil
}

func (p *openRouterProvider) setHeaders(req *http.Request) {
	req.Header.Set("Authorization", "Bearer "+p.apiKey)
	req.Header.Set("Http-Referer", openRouterReferer)
	req.Header.Set("X-Title", openRouterTitle)
}

func detectImageFormat(imageData []byte) (filename, contentType string, err error) {
	if len(imageData) == 0 {
		return "", "", errors.New("ai/openrouter: source image is empty")
	}
	switch http.DetectContentType(imageData) {
	case transform.MimeImagePNG:
		return "source.png", transform.MimeImagePNG, nil
	case transform.MimeImageJPEG:
		return "source.jpg", transform.MimeImageJPEG, nil
	case transform.MimeImageWebP:
		return "source.webp", transform.MimeImageWebP, nil
	case transform.MimeImageGIF:
		return "source.gif", transform.MimeImageGIF, nil
	default:
		return "", "", fmt.Errorf(
			"ai/openrouter: unsupported image format %q",
			http.DetectContentType(imageData),
		)
	}
}
